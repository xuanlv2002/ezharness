/* ChatController：消息发送、取消、决策回传与 SSE 事件流。 */
package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/service"
)

/* 附件输入限制（拖入即暂存，发送只传 tmp/ 路径引用）。 */
const maxAttachFiles = 8 // 单条消息附件数上限

/* SSE 心跳间隔：代理空闲约 200s 断连，20s 注释帧保活足够。 */
const sseHeartbeatInterval = 20 * time.Second

/* ChatController 对话表现层。 */
type ChatController struct {
	Svc       *service.ChatService
	Memory    *service.MemoryService   // 通知聚合：记忆待确认操作（跨会话全局）
	Callbacks *service.CallbackService // 通知聚合：快应用触发（全局）
}

/*
	SendMessage POST /api/sessions/:id/messages（:id=分支根 ID）。

文本与引用至少其一；引用为绝对路径（一切皆资源：拖入暂存的 tmp
文件、画板编辑的图片、AI 生成的文件均可引用）——files 是整文件引用
（附件 chips），refs 带标注片段（文件页「添加到对话」），均经
<reference_file> 记录告知模型。路径须有效且文件存在。dir 是发起端
目录（TUI 启动目录），只进 agent_status 作软提示，不限制访问。
*/
func (c *ChatController) SendMessage(g *gin.Context) {
	var body struct {
		Text  string `json:"text"`
		Files []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"files"`
		Dir  string `json:"dir"`
		Refs []struct {
			Path  string `json:"path"`
			Items []struct {
				Sel  string `json:"sel"`
				Note string `json:"note"`
				From int    `json:"from"`
				To   int    `json:"to"`
			} `json:"items"`
		} `json:"refs"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.Text) == "" && len(body.Files) == 0 && len(body.Refs) == 0 {
		g.JSON(http.StatusBadRequest, gin.H{"error": "text required"})
		return
	}
	if len(body.Files)+len(body.Refs) > maxAttachFiles {
		g.JSON(http.StatusBadRequest, gin.H{"error": "引用过多（单条最多 8 个）"})
		return
	}
	checkPath := func(name, p string) (string, bool) {
		abs, err := filepath.Abs(filepath.FromSlash(p))
		if err != nil || p == "" {
			g.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("引用 %s 路径无效", name)})
			return "", false
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			g.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("引用 %s 不存在或已失效", name)})
			return "", false
		}
		return filepath.ToSlash(abs), true
	}
	refs := make([]hooks.RefFile, 0, len(body.Files)+len(body.Refs))
	for _, f := range body.Files {
		abs, ok := checkPath(f.Name, f.Path)
		if !ok {
			return
		}
		refs = append(refs, hooks.RefFile{Path: abs})
	}
	for _, r := range body.Refs {
		abs, ok := checkPath(filepath.Base(filepath.FromSlash(r.Path)), r.Path)
		if !ok {
			return
		}
		items := make([]hooks.RefItem, 0, len(r.Items))
		for _, it := range r.Items {
			items = append(items, hooks.RefItem{Sel: it.Sel, Note: it.Note, From: it.From, To: it.To})
		}
		refs = append(refs, hooks.RefFile{Path: abs, Items: items})
	}
	if err := c.Svc.Send(g.Param("id"), body.Text, refs, body.Dir); err != nil {
		if errors.Is(err, domain.ErrBusy) {
			g.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, domain.ErrNoAPIKey) {
			g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		g.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* CancelTurn POST /api/sessions/:id/cancel（:id=分支根 ID）。 */
func (c *ChatController) CancelTurn(g *gin.Context) {
	c.Svc.Cancel(g.Param("id"))
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
	Events GET /api/sessions/:id/events（SSE，:id=分支根 ID——按分支路由，

连接时重放该分支的回放帧与未决人机请求；compact 换代对象不变不断线）。
*/
func (c *ChatController) Events(g *gin.Context) {
	sess := c.Svc.Hub.SessionOf(g.Param("id"))
	if sess == nil {
		sess = c.Svc.Hub.ActiveSession()
	}
	fl, ok := g.Writer.(interface{ Flush() })
	if !ok {
		g.JSON(http.StatusInternalServerError, gin.H{"error": "streaming unsupported"})
		return
	}
	/* 订阅与回放快照必须在同一把锁内完成：先回放后订阅会把两步之间
	   发布的 tool_start/model_end 等生命周期帧丢掉，前端因此一直停在
	   「模型思考中」且看不到工具卡。订阅先于写响应，回放期间的新帧
	   在 channel 里排队，顺序仍然正确。 */
	frames, turnActive, ch, unsub := sess.SubscribeWithReplay()
	defer unsub()

	g.Header("Content-Type", "text/event-stream")
	g.Header("Cache-Control", "no-cache")
	g.Header("Connection", "keep-alive")
	fmt.Fprint(g.Writer, ": connected\n\n")

	/* 建连首帧：当前轮运行态（前端复位 busy / 截断本地本轮块，配合
	随后的整轮回放干净重建——防断线重连导致的重复块与卡死） */
	if data, err := json.Marshal(domain.ReplaySync(turnActive)); err == nil {
		fmt.Fprintf(g.Writer, "data: %s\n\n", data)
	}
	for _, frame := range frames {
		fmt.Fprintf(g.Writer, "data: %s\n\n", frame)
	}
	fl.Flush()

	hb := g.Request.Context()
	// 心跳注释帧：SSE 经代理（Vite dev proxy 等）空闲约 200s 被断，
	// 周期性写入保持连接活性（注释行不触发前端 onmessage）。
	hbTick := time.NewTicker(sseHeartbeatInterval)
	defer hbTick.Stop()
	for {
		select {
		case <-hb.Done():
			return
		case <-hbTick.C:
			if _, err := fmt.Fprint(g.Writer, ": hb\n\n"); err != nil {
				return
			}
			fl.Flush()
		case frame := <-ch:
			if _, err := fmt.Fprintf(g.Writer, "data: %s\n\n", frame.Data); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

/* DecideApprove POST /api/sessions/:id/decisions/approve（:id=分支根 ID）。 */
func (c *ChatController) DecideApprove(g *gin.Context) {
	var body struct {
		CallID  string `json:"callId" binding:"required"`
		Approve bool   `json:"approve"`
		Reason  string `json:"reason"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Svc.DecideApprove(g.Param("id"), body.CallID, body.Approve, body.Reason)
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
DecidePlan POST /api/sessions/:id/decisions/plan（:id=分支根 ID）。
confirm 放行落盘；feedback 带意见交回模型重做。
*/
func (c *ChatController) DecidePlan(g *gin.Context) {
	var body struct {
		CallID   string `json:"callId" binding:"required"`
		Action   string `json:"action" binding:"required"`
		Feedback string `json:"feedback"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Action != hooks.PlanActionConfirm && body.Action != hooks.PlanActionFeedback {
		g.JSON(http.StatusBadRequest, gin.H{"error": "action 需为 confirm 或 feedback"})
		return
	}
	c.Svc.DecidePlan(g.Param("id"), body.CallID, body.Action, body.Feedback)
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
DecideCua POST /api/sessions/:id/decisions/cua（:id=分支根 ID）：电脑操作审批卡。
action 三选一：session（同意，本会话生效）/ whitelist（同意并加入全局白名单）/ deny（拒绝）。
*/
func (c *ChatController) DecideCua(g *gin.Context) {
	var body struct {
		CallID string `json:"callId" binding:"required"`
		Action string `json:"action" binding:"required"`
		Reason string `json:"reason"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	switch body.Action {
	case hooks.CuaActionApprove, hooks.CuaActionSession, hooks.CuaActionWhitelist, hooks.CuaActionDeny:
	default:
		g.JSON(http.StatusBadRequest, gin.H{"error": "action 需为 approve / session / whitelist / deny"})
		return
	}
	c.Svc.DecideCua(g.Param("id"), body.CallID, body.Action, body.Reason)
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
DecideTakeover POST /api/sessions/:id/decisions/takeover（:id=分支根 ID）：接管审批卡。
action 二选一：allow（同意接管，释放用户锁）/ deny（拒绝，可带理由）。
*/
func (c *ChatController) DecideTakeover(g *gin.Context) {
	var body struct {
		CallID string `json:"callId" binding:"required"`
		Action string `json:"action" binding:"required"`
		Reason string `json:"reason"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Action != hooks.TakeoverActionAllow && body.Action != hooks.TakeoverActionDeny {
		g.JSON(http.StatusBadRequest, gin.H{"error": "action 需为 allow 或 deny"})
		return
	}
	c.Svc.DecideTakeover(g.Param("id"), body.CallID, body.Action, body.Reason)
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* DecideMcpAuth POST /api/sessions/:id/decisions/mcp-auth（:id=分支根 ID）。 */
func (c *ChatController) DecideMcpAuth(g *gin.Context) {
	var body struct {
		CallID string `json:"callId" binding:"required"`
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Svc.DecideMcpAuth(g.Param("id"), body.CallID, body.OK, body.Reason)
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/*
	Notifications GET /api/notifications：全分支未决人机请求、完成通知、

记忆待确认与定时回调触发汇总（通知栏全局轮询数据源；纯读无状态，后台
分支的请求也在此可达）。组间按最新条目时间排序（Hub.Sessions 遍历序
随机），保证轮询结果顺序稳定。
*/
func (c *ChatController) Notifications(g *gin.Context) {
	type noticeGroup struct {
		RootID string                 `json:"rootId"`
		Items  []domain.PendingNotice `json:"items"`
	}
	out := []noticeGroup{}
	for _, s := range c.Svc.Hub.Sessions() {
		items := s.PendingNotices()
		// 会话最近一轮的完成通知（kind=info）与未决请求同列，按时间排序
		if done := s.CompletedNotice(); done != nil {
			items = append(items, *done)
		}
		if len(items) == 0 {
			continue
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Ts > items[j].Ts })
		out = append(out, noticeGroup{RootID: s.Root(), Items: items})
	}
	// 记忆待确认操作是全局的（不隶属分支）：独立一组，点击在通知内处理；
	// 组内同样按时间降序（与其他组一致：新的在前），组间比较才正确
	if c.Memory != nil {
		if items := c.Memory.MemoryPendingNotices(g.Request.Context()); len(items) > 0 {
			sort.Slice(items, func(i, j int) bool { return items[i].Ts > items[j].Ts })
			out = append(out, noticeGroup{RootID: "memory", Items: items})
		}
	}
	// 定时回调触发通知同样是全局的：独立一组，点击跳会话或任务详情
	if c.Callbacks != nil {
		if items := c.Callbacks.Notices(); len(items) > 0 {
			out = append(out, noticeGroup{RootID: "callbacks", Items: items})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Items[0].Ts > out[j].Items[0].Ts
	})
	g.JSON(http.StatusOK, out)
}

/*
	DismissNotification POST /api/sessions/:id/notifications/dismiss：关闭该

会话的完成通知或全局定时回调通知（:id=分支根 ID / callbacks；仅完成/
回调通知可关，未决请求走决策端点）。
*/
func (c *ChatController) DismissNotification(g *gin.Context) {
	var body struct {
		CallID string `json:"callId" binding:"required"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if g.Param("id") == "callbacks" {
		if c.Callbacks != nil {
			c.Callbacks.DismissNotice(body.CallID)
		}
		g.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	if s := c.Svc.Hub.SessionOf(g.Param("id")); s != nil {
		s.DismissCompleted(body.CallID)
	}
	g.JSON(http.StatusOK, gin.H{"ok": true})
}

/* DecideAnswer POST /api/sessions/:id/decisions/answer（:id=分支根 ID）。 */
func (c *ChatController) DecideAnswer(g *gin.Context) {
	var body struct {
		CallID string `json:"callId" binding:"required"`
		Input  string `json:"input"`
	}
	if err := g.ShouldBindJSON(&body); err != nil {
		g.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Svc.DecideAnswer(g.Param("id"), body.CallID, body.Input)
	g.JSON(http.StatusOK, gin.H{"ok": true})
}
