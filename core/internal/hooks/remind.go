/*
remind 是系统提醒 hook：负责"系统→模型"的单向旁路消息——快照（水位/时间）、
变更（reschange 基线 diff）、收尾（end_reason）三段。
变更检测依赖 session 域基线，故留在此处而非可下沉的纯工具 hook。
*/
package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/xuanlv2002/ezloop/event"
	"github.com/xuanlv2002/ezloop/ext/fs"
	"github.com/xuanlv2002/ezloop/types"
)

/* StatusTag 是水位快照记录的包裹标签。 */
const StatusTag = "agent_status"

/* EventStatus 是水位快照事件（Data 为 StatusData）。 */
const EventStatus = event.EventType("status.snapshot")

/* ResChangeTag 是资源变更记录的包裹标签（前端按它识别渲染变更卡）。 */
const ResChangeTag = "resource_change"

/* EventResChange 是资源变更事件（Data 为 []string 变更条目）。 */
const EventResChange = event.EventType("resource.change")

/* EndReasonTag 是轮终止记录的包裹标签。 */
const EndReasonTag = "end_reason"

/*
StatusData 是水位快照载荷（SSE status.snapshot 的 Data；注入消息
历史的正文是中文语义化文本，见 renderStatus）。
*/
type StatusData struct {
	Now                string   `json:"now"`
	SinceLastOutputMin int64    `json:"sinceLastOutputMin"` // 0 = 无记录
	CtxTokens          int      `json:"ctxTokens"`
	CtxWindow          int      `json:"ctxWindow"`
	SuggestCompact     bool     `json:"suggestCompact"`
	Model              string   `json:"model,omitempty"` // 当前主模型摘要（名称+视觉能力）
	Dir                string   `json:"dir,omitempty"`   // TUI 发起轮的工作目录（仅提示）
	Terms              []string `json:"terms,omitempty"` // 运行中终端名（非持久状态，每轮现查）
	Tabs               []string `json:"tabs,omitempty"`  // 开启中的浏览器标签（同上）
}

/* turnDirKey 携带发起一轮的工作目录（TUI 启动目录），只用于提示，不做访问限制。 */
type turnDirKey struct{}

/* WithTurnDir 把发起端目录放进轮 ctx（空串原样返回）。 */
func WithTurnDir(ctx context.Context, dir string) context.Context {
	if dir == "" {
		return ctx
	}
	return context.WithValue(ctx, turnDirKey{}, dir)
}

/* TurnDir 取本轮发起端目录（空 = 未提供）。 */
func TurnDir(ctx context.Context) string {
	dir, _ := ctx.Value(turnDirKey{}).(string)
	return dir
}

/* Remind 实现系统提醒（快照段 + 收尾段；变更段见 reschange.go）。 */
type Remind struct {
	fsys      fs.FileSystem
	store     *Store
	ctxTokens func() int
	ctxWindow int
	mcpList   func() []StatusMcp
	mcpOff    func() []string    // 可空：已停用 MCP server 名（与启用清单互补，启停 diff 用）
	disabled  func() []string    // 可空：禁用技能目录名（实时读设置快照）
	terms     func() []string    // 可空：运行中终端名（终端/浏览器是进程生命周期态，重启即失，
	tabs      func() []string    // 不进 system 固定段，走每轮快照——与 skill/mcp 类持久资源分界
	model     func() string      // 可空：主模型摘要（名称+视觉）；快照行展示 + 变更基线 diff
	modelList func() []StatusMcp // 可空：可选模型清单（名称+能力）；资源变更 diff + available 清单
	modelOff  func() []string    // 可空：已关闭模型名（与可用清单互补，启停 diff 用）
	media     func() []StatusMcp // 可空：多媒体三类能力清单（名称+生效模型/未配置）；变更 diff + available 清单
	caps      func() []string    // 可空：当前开启的能力 id（能力开关 diff 与技能清单过滤）
	planRoot  string             // 计划归属的分支根 ID（空=不注入计划）
}

/*
NewRemind 创建系统提醒 hook。ctxTokens 返回最近一次模型调用的 prompt
tokens；ctxWindow 是主模型上下文窗口（<=0 由调用方兜底默认）；
mcpList 返回启用的 server 清单（仅作变更基线）；disabled 可空；
terms/tabs 可空：运行中终端名与浏览器标签名（每轮现查注入快照）。
*/
func NewRemind(fsys fs.FileSystem, store *Store, ctxTokens func() int, ctxWindow int,
	mcpList func() []StatusMcp, disabled func() []string,
	terms func() []string, tabs func() []string) *Remind {
	return &Remind{fsys: fsys, store: store, ctxTokens: ctxTokens, ctxWindow: ctxWindow,
		mcpList: mcpList, disabled: disabled, terms: terms, tabs: tabs}
}

func (h *Remind) Name() string { return "remind" }

/*
	SetModelBrief 注入主模型摘要（"名称（支持/不支持视觉）"；实时读模型快照，

Assemble 装配后换模型经 Reassemble 重装）。快照段展示 + 资源变更基线 diff 共用。
*/
func (h *Remind) SetModelBrief(fn func() string) { h.model = fn }

/* SetModelList 注入可选模型清单（名称+能力；实时读快照）——新增/移除走资源变更。 */
func (h *Remind) SetModelList(fn func() []StatusMcp) { h.modelList = fn }

/* SetMcpOff 注入已停用 MCP server 名（与启用清单互补）——启用/停用走资源变更。 */
func (h *Remind) SetMcpOff(fn func() []string) { h.mcpOff = fn }

/* SetModelOff 注入已关闭模型名（与可用清单互补）——启用/停用走资源变更。 */
func (h *Remind) SetModelOff(fn func() []string) { h.modelOff = fn }

/*
	SetMedia 注入多媒体能力清单（三类能力 + 生效模型/未配置）——启用、

关闭、切换生成模型走资源变更。
*/
func (h *Remind) SetMedia(fn func() []StatusMcp) { h.media = fn }

/* SetCapabilities 注入当前开启的能力 id（关闭/开启能力经 resource_change 告知）。 */
func (h *Remind) SetCapabilities(fn func() []string) { h.caps = fn }

/* SetPlanRoot 注入计划归属分支根（每轮若有计划则追加进 agent_status）。 */
func (h *Remind) SetPlanRoot(rootID string) { h.planRoot = rootID }

/* OnStart 轮首两段：变更段（有变化才说话）在前、快照段照旧每轮一条。 */
func (h *Remind) OnStart(ctx context.Context, state *types.LoopState) error {
	if groups, lists := h.buildChanges(ctx); len(groups) > 0 {
		h.insertBeforeLastUser(state, types.Message{Role: types.RoleUser,
			Content: renderResChange(groups, lists)})
		state.EmitEvent(EventResChange, flattenResChange(groups))
	}
	data := h.buildSnapshot(ctx)
	plan, _ := LoadPlan(ctx, h.fsys, h.planRoot)
	h.insertBeforeLastUser(state, types.Message{Role: types.RoleUser,
		Content: "<" + StatusTag + ">\n" + renderStatus(data, plan) + "\n</" + StatusTag + ">"})
	state.EmitEvent(EventStatus, data)
	return nil
}

/*
	insertBeforeLastUser 插入到末条 user 消息之前（startHooks 运行时

末条必为本轮 input）；无 user 时追加。
*/
func (h *Remind) insertBeforeLastUser(state *types.LoopState, msg types.Message) {
	if n := len(state.Messages); n > 0 && state.Messages[n-1].Role == types.RoleUser {
		state.Messages = slices.Insert(state.Messages, n-1, msg)
	} else {
		state.Messages = append(state.Messages, msg)
	}
}

/*
buildSnapshot 组装水位快照数据（时间/距上次输出/水位/压缩建议）。
*/
func (h *Remind) buildSnapshot(ctx context.Context) StatusData {
	now := time.Now()
	data := StatusData{
		Now:       now.Format("2006-01-02 15:04"),
		CtxTokens: h.ctxTokens(),
		CtxWindow: h.ctxWindow,
	}
	if last := h.store.LastOutputAt(); last > 0 {
		data.SinceLastOutputMin = (now.UnixMilli() - last) / 60000
	}
	if h.model != nil {
		data.Model = h.model()
	}
	if h.ctxWindow > 0 && data.CtxTokens > h.ctxWindow*7/10 {
		data.SuggestCompact = true
	}
	if h.terms != nil {
		data.Terms = h.terms()
	}
	if h.tabs != nil {
		data.Tabs = h.tabs()
	}
	data.Dir = TurnDir(ctx)
	return data
}

/*
renderStatus 把快照数据渲染成模型可读的中文文本（行格式是前后端契约：
前端历史重建按关键词"整理上下文"识别异常行进时间线，普通轮次只在
右上角——改行格式须同步前端解析）。
*/
func renderStatus(d StatusData, plan *SessionPlan) string {
	var b strings.Builder
	b.WriteString("当前时间：" + d.Now)
	if d.Dir != "" {
		b.WriteString("\n终端工作目录：" + d.Dir + "（仅提示：优先在此目录内操作，越界先确认）")
	}
	if d.CtxWindow > 0 {
		fmt.Fprintf(&b, "\n上下文水位：%d / %d tokens", d.CtxTokens, d.CtxWindow)
		if d.SuggestCompact {
			b.WriteString("（已超窗口 70%，建议调用 trim_context 整理上下文）")
		}
	}
	if d.SinceLastOutputMin > 0 {
		fmt.Fprintf(&b, "\n距上次输出：%d 分钟", d.SinceLastOutputMin)
	}
	if d.Model != "" {
		b.WriteString("\n当前主模型：" + d.Model)
	}
	b.WriteString("\n当前运行中终端：" + namesOrNone(d.Terms))
	b.WriteString("\n当前开启浏览器标签：" + namesOrNone(d.Tabs))
	if plan != nil {
		renderPlan(&b, plan)
	}
	return b.String()
}

/* renderPlan 把计划五段追加进快照（多行压平，防模型伪造状态行）。 */
func renderPlan(b *strings.Builder, plan *SessionPlan) {
	if plan.Goal != "" {
		b.WriteString("\n当前任务计划：目标：" + oneLine(plan.Goal, 200))
	}
	if plan.Context != "" {
		b.WriteString("\n背景：" + oneLine(plan.Context, 600))
	}
	if plan.Design != "" {
		b.WriteString("\n方案：" + oneLine(plan.Design, 2000))
	}
	for _, p := range plan.Progress {
		b.WriteString("\n- [" + planStatusLabel(p.Status) + "] " + oneLine(p.Title, 160))
	}
	if plan.Verify != "" {
		b.WriteString("\n验证：" + oneLine(plan.Verify, 400))
	}
	// 已全部完成却没 clear 的计划不该滞留：随快照催模型收尾（目标达成 clear / 未完继续）
	done := 0
	for _, p := range plan.Progress {
		if p.Status == PlanCompleted {
			done++
		}
	}
	if len(plan.Progress) > 0 && done == len(plan.Progress) {
		b.WriteString("\n该计划已全部完成但未清除：目标达成请调用 plan action=clear；工作未结束请更新计划")
	}
}

/* planStatusLabel 把进度状态渲染成中文。 */
func planStatusLabel(status string) string {
	switch status {
	case PlanRunning:
		return "执行中"
	case PlanCompleted:
		return "已完成"
	}
	return "待执行"
}

/*
	namesOrNone 清单渲染为顿号连接（空给"（无）"；压平换行防伪造行——

条目格式"name（补充段）[id]"与补充段长度由构造侧 service 包控制，尾部
id 不能在这里截断）。
*/
func namesOrNone(names []string) string {
	if len(names) == 0 {
		return "（无）"
	}
	clean := make([]string, 0, len(names))
	for _, n := range names {
		clean = append(clean, strings.ReplaceAll(strings.ReplaceAll(n, "\r", ""), "\n", " "))
	}
	return strings.Join(clean, "、")
}

/*
renderResChange 渲染资源变更记录：分组标题（## 类别）+ 条目行“- ”是前端
解析契约（只取 “- ” 行，标题行忽略）；随后只附「本轮有变化的类别」的
变更后清单（available_ 行不带前缀，前端变更卡自然忽略）。能力清单
（快应用/回调/多媒体/记忆）住在各自的 <tool-guide> 里每轮现算，不在此重复。
*/
func renderResChange(groups []ResChangeGroup, l resChangeLists) string {
	var b strings.Builder
	b.WriteString("<" + ResChangeTag + ">")
	b.WriteString("\n（系统检测到的本轮资源变更，非用户发言，无需回应，无需回溯处理）")
	for _, g := range groups {
		b.WriteString("\n## " + g.Title)
		for _, it := range g.Items {
			b.WriteString("\n- " + it)
		}
	}
	// 变更后清单：只列本轮有变化的类别（没变的不重复，避免上下文里堆长清单）
	c := l.changed
	if c.skills || c.mcps || c.models || c.media || c.apps || c.callbacks {
		b.WriteString("\n变更后清单（仅本轮有变化的类别，以此为准；不要读取 memory/skills、mcp.json、callbacks.json、apps 目录来发现）：")
	}
	if c.skills {
		if len(l.skills) > 0 {
			for _, s := range l.skills {
				b.WriteString("\navailable_skill: " + s.Name + " - " + descOrNone(s.Desc))
			}
		} else {
			b.WriteString("\navailable_skill: （无）")
		}
		if len(l.skillsOff) > 0 {
			b.WriteString("\n技能未启用（不可用，load_skill 会拒绝，不要尝试）：" + strings.Join(l.skillsOff, "、"))
		}
	}
	if c.mcps {
		if len(l.mcps) > 0 {
			for _, m := range l.mcps {
				b.WriteString("\navailable_mcp: " + m.Name + " - " + descOrNone(m.Desc))
			}
		} else {
			b.WriteString("\navailable_mcp: （无）")
		}
		if len(l.mcpsOff) > 0 {
			b.WriteString("\nMCP 服务未启用（不可调用，不要尝试）：" + strings.Join(l.mcpsOff, "、"))
		}
	}
	if c.models {
		if len(l.models) > 0 {
			var ns []string
			for _, m := range l.models {
				ns = append(ns, m.Name+"（"+descOrNone(m.Desc)+"）")
			}
			b.WriteString("\navailable_model: " + strings.Join(ns, "、"))
		} else {
			b.WriteString("\navailable_model: （无）")
		}
		if len(l.modelsOff) > 0 {
			b.WriteString("\n模型未启用（不可用于 task/model_call）：" + strings.Join(l.modelsOff, "、"))
		}
	}
	if c.media {
		var parts []string
		for _, m := range l.media {
			parts = append(parts, m.Name+"="+descOrNone(m.Desc))
		}
		b.WriteString("\navailable_media: " + strings.Join(parts, "；"))
	}
	if c.apps {
		if len(l.apps) > 0 {
			for _, a := range l.apps {
				line := "\navailable_app: " + a.Name
				if a.Title != "" && a.Title != a.Name {
					line += "（" + a.Title + "）"
				}
				if a.Version != "" {
					line += " v" + a.Version
				}
				if a.Callable {
					line += "〔可调用〕"
				}
				b.WriteString(line + " - " + descOrNone(a.Description))
			}
		} else {
			b.WriteString("\navailable_app: （无）")
		}
	}
	if c.callbacks {
		if len(l.callbacks) > 0 {
			for _, t := range l.callbacks {
				line := "\navailable_callback: [" + t.ID + "] " + oneLine(t.Title, 80) + " - " + t.Schedule.Summary()
				if !t.Enabled {
					line += "（停用）"
				}
				b.WriteString(line)
			}
		} else {
			b.WriteString("\navailable_callback: （无）")
		}
	}
	b.WriteString("\n</" + ResChangeTag + ">")
	return b.String()
}

/* descOrNone 空描述给括号说明，避免清单行以 " - " 空尾巴收尾。 */
func descOrNone(desc string) string {
	if d := oneLine(desc, 200); d != "" {
		return d
	}
	return "（无描述）"
}

/*
OnEnd 收尾段：先记录最近输出时间（下轮"距上次输出"用，无条件——
含 fork），fork 历史只存增量不记收尾（终止语义归主循环），随后追加
<end_reason>（轮次/时长/结束时间/原因；本轮发生过话题压缩时附说明
——压缩翻页后本记录落在新会话开头，需自解释，否则模型莫名收到一条
来历不明的消息）。
*/
func (h *Remind) OnEnd(_ context.Context, state *types.LoopState) error {
	h.store.SetLastOutputAt(time.Now().UnixMilli())
	if state.ForkID != "" {
		return nil
	}
	var b strings.Builder
	b.WriteString("<" + EndReasonTag + ">")
	b.WriteString("\n（系统自动记录的轮次收尾信息，非用户发言，无需回应）")
	fmt.Fprintf(&b, "\n运行轮次：%d", state.Iteration)
	fmt.Fprintf(&b, "\n运行时长：%s", humanDur(time.Since(state.StartedAt))) // EndedAt 在 endHooks 全部跑完后才设置
	fmt.Fprintf(&b, "\n结束时间：%s", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "\n结束原因：%s", FriendlyStop(string(state.StopReason)))
	if u := state.Usage; u.PromptTokens+u.CompletionTokens > 0 {
		fmt.Fprintf(&b, "\n本轮用量：%d→%d tokens（缓存 %d）", u.PromptTokens, u.CompletionTokens, u.CachedTokens)
	}
	if state.LastError != nil {
		fmt.Fprintf(&b, "\n错误详情：%s", oneLine(state.LastError.Error(), 300))
	}
	if state.Metadata["compacted"] == true {
		b.WriteString("\n话题压缩：本轮结束时上下文水位达到阈值，上一会话已压缩归档并开启新会话，" +
			"本条记录随翻页落在新会话开头，仅用于说明上一会话的收尾情况。")
	}
	b.WriteString("\n</" + EndReasonTag + ">")
	state.AppendMessage(types.Message{Role: types.RoleUser, Content: b.String()})
	return nil
}

/*
	oneLine 压平换行并按 rune 截断（错误详情进 end_reason 单行展示，

HTTP 错误响应体可能多行或超长）。
*/
func oneLine(s string, max int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

/* humanDur 把轮耗时渲染成中文短语（"45 秒"、"3 分 12 秒"）。 */
func humanDur(d time.Duration) string {
	switch {
	case d <= 0:
		return "不足 1 秒"
	case d < time.Minute:
		return fmt.Sprintf("%.0f 秒", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%d 小时 %d 分钟", int(d.Hours()), int(d.Minutes())%60)
	}
}

/* FriendlyStop 把轮停止原因映射为终止分类（end_reason 记录用）。 */
func FriendlyStop(reason string) string {
	switch reason {
	case "completed":
		return "正常结束"
	case "cancelled":
		return "手动停止"
	case "max_iterations":
		return "达到迭代上限"
	case "aborted":
		return "策略中止"
	case "error":
		return "执行出错"
	case "":
		return "正常结束"
	}
	return "本轮结束（" + reason + "）"
}

/* ParseStatusTag 从消息内容解析 <agent_status> 载荷（非状态记录返回 nil）。 */
func ParseStatusTag(content string) *StatusData {
	open, close := "<"+StatusTag+">", "</"+StatusTag+">"
	i := strings.Index(content, open)
	if i < 0 {
		return nil
	}
	rest := content[i+len(open):]
	j := strings.Index(rest, close)
	if j < 0 {
		return nil
	}
	var d StatusData
	if json.Unmarshal([]byte(strings.TrimSpace(rest[:j])), &d) != nil {
		return nil
	}
	return &d
}

/*
	LastCtxTokens 从历史尾部找最近一条状态记录的水位（旧快照无

ctxTokens 字段时的恢复兜底；找不到返回 0）。
*/
func LastCtxTokens(msgs []types.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != types.RoleUser {
			continue
		}
		if d := ParseStatusTag(msgs[i].Content); d != nil && d.CtxTokens > 0 {
			return d.CtxTokens
		}
	}
	return 0
}
