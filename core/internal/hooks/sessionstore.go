/*
sessionstore 将会话持久化为两件：trace.jsonl（消息行与调用链 span 行
同文件追加，只增不改）+ session.json（会话状态，每轮原子覆盖写）。
fork 写 forks/ 子目录，只存增量。
*/
package hooks

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xuanlv2002/ezloop/ext/fs"
	"github.com/xuanlv2002/ezloop/ext/hook/task"
	"github.com/xuanlv2002/ezloop/ext/provider/provutil"
	"github.com/xuanlv2002/ezloop/types"
)

/* SessionsDir 是会话根目录（工作目录相对）。 */
const SessionsDir = "sessions"

/* AppendFS 在 FileSystem 之上提供追加写。 */
type AppendFS interface {
	fs.FileSystem
	Append(ctx context.Context, p string, data []byte) error
}

/* resSnapV 是资源基线格式版本：V 不等的旧快照视为未建（静默重建，不报变更）。 */
const resSnapV = 11

/* ResSnapshot 是 agent_status 的变更对比快照（skill/mcp/主模型/长期记忆 基线；启停分列）。 */
type ResSnapshot struct {
	V         int      `json:"v,omitempty"`
	Skills    []string `json:"skills,omitempty"`    // 启用中技能名
	SkillsOff []string `json:"skillsOff,omitempty"` // 已停用技能名（启停 diff 用）
	Tools     []string `json:"tools,omitempty"`     // agent 实际工具名（能力开关后工具增删 diff 用）
	Mcps      []string `json:"mcps,omitempty"`      // 启用中 MCP server 名
	McpsOff   []string `json:"mcpsOff,omitempty"`   // 已停用 MCP server 名（启停 diff 用）
	Models    []string `json:"models,omitempty"`    // 可选模型名清单（新增/移除进 resource_change）
	ModelsOff []string `json:"modelsOff,omitempty"` // 已关闭模型名（启停 diff 用）
	Media     []string `json:"media,omitempty"`     // 多媒体能力签名（"能力|模型"，启用/关闭/换模型进 resource_change）
	Model     string   `json:"model,omitempty"`     // 主模型摘要（名称+视觉；切换进 resource_change）
	Memory    []string `json:"memory,omitempty"`    // user/soul 条目签名（"目标 id|text"，增删改进 resource_change）
	Projects  []string `json:"projects,omitempty"`  // 项目索引签名（"id|name"，增删/改名进 resource_change）
	Apps      []string `json:"apps,omitempty"`      // 快应用签名（"id|title|version|callable|description"，增删改进 resource_change）
	Callbacks []string `json:"callbacks,omitempty"` // 定时回调签名（"id|title|kind|enabled|schedule|target|hash"，增删改进 resource_change）
	Caps      []string `json:"caps,omitempty"`      // 开启的能力 id（关闭/开启能力进 resource_change，告知已存在会话）
}

/* ForkOrigin 是 fork 线的展示元数据（时间线渲染"分叉自 X"，非结构依赖）。 */
type ForkOrigin struct {
	SourceID string `json:"sourceId,omitempty"`
	Title    string `json:"title,omitempty"` // 源 session 名称（记忆页"来自 X"展示；非分支名）
	Anchor   int    `json:"anchor,omitempty"`
}

/* SnapEdge 是会话的向上引用边（创建时写死，不可变）。 */
type SnapEdge struct {
	TargetID   string      // 引用目标（""=空根）
	Anchor     int         // fork：复制的消息前缀长度（含选中消息）
	SeedKind   string      // new | fork | compress
	ForkedFrom *ForkOrigin // fork 线的出处标签
}

/* SessionSnap 是一次会话的快照（Messages 由 LoadSnap 从 trace.jsonl 合成）。 */
type SessionSnap struct {
	ID             string          `json:"id"`
	CreatedAt      int64           `json:"createdAt"`
	Title          string          `json:"title,omitempty"` // session 自己的名称（本代首条 user；与线标题独立）
	Input          string          `json:"input,omitempty"`
	Messages       []types.Message `json:"-"`                      // 运行时合成：trace.jsonl 消息行（剥 system）
	MsgCount       int             `json:"msgCount,omitempty"`     // 消息条数（树/列表免读 trace 全文）
	SystemPrompt   string          `json:"systemPrompt"`           // 渲染后完整 system（恢复零逻辑）
	SystemBase     string          `json:"systemBase"`             // 基础段（人格+记忆+skill/mcp 列表）
	SystemGuides   string          `json:"systemGuides,omitempty"` // 会话创建时冻结的 tool-guide 附录（恢复后不变）
	SummaryBlock   string          `json:"summaryBlock,omitempty"` // compact 摘要段
	Tools          []string        `json:"tools,omitempty"`
	Model          string          `json:"model,omitempty"`
	CompactSummary string          `json:"compactSummary,omitempty"` // 上一 session 的摘要
	TargetID       string          `json:"targetId,omitempty"`       // 向上边目标（""=空根）
	Anchor         int             `json:"anchor,omitempty"`         // fork：复制的消息前缀长度
	SeedKind       string          `json:"seedKind,omitempty"`       // new | fork | compress
	LineRoot       string          `json:"lineRoot,omitempty"`       // 所属分支根 ID（冗余，链操作 O(1)）
	ForkedFrom     *ForkOrigin     `json:"forkedFrom,omitempty"`     // 分叉出处（展示元数据）
	ForkAnswer     string          `json:"forkAnswer,omitempty"`     // 分身的最终回答（列表摘要免读 trace）
	LastOutputAt   int64           `json:"lastOutputAt,omitempty"`   // agent_status 距上次输出用
	Snapshot       *ResSnapshot    `json:"snapshot,omitempty"`       // 资源清单快照（nil = 基线未建）
	Usage          types.Usage     `json:"usage"`                    // 本会话累计用量（状态卡展示）
	CtxTokens      int             `json:"ctxTokens,omitempty"`      // 最近一次模型调用的上下文水位
	CtxWindow      int             `json:"ctxWindow,omitempty"`      // 主模型上下文窗口
	Iterations     int             `json:"iterations"`
	StopReason     string          `json:"stopReason"`
	StartedAt      time.Time       `json:"startedAt"`
	EndedAt        time.Time       `json:"endedAt"`
	Archived       bool            `json:"archived"` // compact 后上一世代封存，不作恢复候选
}

/*
Prefs 是随会话保存的模型与请求偏好：思考档位、审批档位、主模型名。
新会话从“跳转来的会话”复制一份，没有来源时为空/默认；不写全局设置。
*/
type Prefs struct {
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	ApproveMode     string `json:"approveMode,omitempty"`
	ActiveModel     string `json:"activeModel,omitempty"`
	/* 电脑操作（computer use）：本会话已授权的应用（exe 名，小写）。
	用户在审批确认卡同意后加入，同应用下次免卡；新建分支/分叉不继承。 */
	CuaApps []string `json:"cuaApps,omitempty"`
}

/* Store 实现 EndHook：轮末追加消息行并覆盖写状态。 */
type Store struct {
	fsys     AppendFS
	mu       sync.Mutex
	id       string
	title    string     // session 自己的名称（与线标题独立：线=分支身份，session=世代名）
	sys      *SysPrompt // system 唯一来源，OnEnd 取值 pin 进快照
	tool     string     // 主模型名（宿主注入）
	prefs    Prefs      // 本会话模型/思考/审批偏好（随快照落盘）
	snap     *ResSnapshot
	last     int64                       // lastOutputAt（status hook 维护）
	prevID   string                      // compact 链：上一 session ID（SetPrev 设置）
	prevSum  string                      // compact 链：上一 session 摘要
	edge     SnapEdge                    // 当前会话向上边（恢复/fork 时注入，OnEnd 落盘）
	lineRoot string                      // 所属分支根 ID（SetID 不清：compact 换代不换线）
	usage    types.Usage                 // 本会话累计用量（OnEnd 累计并随快照落盘）
	runID    string                      // 本轮开始时的会话 ID（compact 轮内切库时拒绝把用量记入新库）
	ctx      func() (tokens, window int) // 上下文水位与窗口（宿主注入，快照落盘用）
}

/* NewStore 创建存储 hook。id 为空自动生成。 */
func NewStore(fsys AppendFS, id string) *Store {
	if id == "" {
		id = NewSessionID()
	}
	return &Store{fsys: fsys, id: id}
}

/* BindSys 绑定 system 来源与模型名（Assemble 时注入）。 */
func (h *Store) BindSys(sys *SysPrompt, model string) {
	h.mu.Lock()
	h.sys, h.tool = sys, model
	h.mu.Unlock()
}

/* ID 返回当前会话 ID。 */
func (h *Store) ID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.id
}

/* SetID 切换会话（后续轮次写入新 ID 的文件夹）。lineRoot 不清：compact 换代不换线。 */
func (h *Store) SetID(id string) {
	if id == "" {
		return
	}
	h.mu.Lock()
	if id != h.id {
		h.id = id
		h.snap = nil // 新会话资源基线由 status hook 重建
		h.last = 0
		h.prevID, h.prevSum = "", ""
		h.edge = SnapEdge{}
		h.usage = types.Usage{} // 新会话用量重新累计
		h.title = ""            // 新代未命名起步，落盘时按本代首条 user 命名
	}
	h.mu.Unlock()
}

/* SetLineRoot 记录所属分支根 ID（会话创建/恢复时注入）。 */
func (h *Store) SetLineRoot(root string) {
	h.mu.Lock()
	if root != "" {
		h.lineRoot = root
	}
	h.mu.Unlock()
}

/* SetTitle 设置 session 名称（恢复快照时注入；fork 创建时锚点名）。 */
func (h *Store) SetTitle(title string) {
	h.mu.Lock()
	h.title = title
	h.mu.Unlock()
}

/* Title 返回 session 名称（空 = 未命名，落盘时按本代首条 user 命名）。 */
func (h *Store) Title() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.title
}

/* LineRoot 返回所属分支根 ID（空 = 未知，调用方兜底）。 */
func (h *Store) LineRoot() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lineRoot
}

/* SetEdge 注入当前会话的向上边（恢复/fork 会话时；SetID 后调用）。 */
func (h *Store) SetEdge(e SnapEdge) {
	h.mu.Lock()
	h.edge = e
	h.mu.Unlock()
}

/* Edge 返回当前会话的向上边。 */
func (h *Store) Edge() SnapEdge {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.edge
}

/* BindCtx 注入上下文水位与窗口（Assemble 时调用）。 */
func (h *Store) BindCtx(fn func() (tokens, window int)) {
	h.mu.Lock()
	h.ctx = fn
	h.mu.Unlock()
}

/* CtxInfo 返回上下文水位与窗口（未绑定时 0,0）。 */
func (h *Store) CtxInfo() (int, int) {
	h.mu.Lock()
	fn := h.ctx
	h.mu.Unlock()
	if fn == nil {
		return 0, 0
	}
	return fn()
}

/* Usage 返回本会话累计用量副本。 */
func (h *Store) Usage() types.Usage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.usage
}

/* SeedUsage 恢复快照时注入累计用量（SetID 之后调用）。 */
func (h *Store) SeedUsage(u types.Usage) {
	h.mu.Lock()
	h.usage = u
	h.mu.Unlock()
}

/* ResSnap 返回资源清单快照（nil = 基线未建）。 */
func (h *Store) ResSnap() *ResSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap
}

/* SetResSnap 更新资源清单快照。 */
func (h *Store) SetResSnap(s *ResSnapshot) {
	h.mu.Lock()
	h.snap = s
	h.mu.Unlock()
}

/* Prefs 返回本会话偏好副本（模型/思考/审批；零值=默认）。 */
func (h *Store) Prefs() Prefs {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prefs
}

/* SetPrefs 更新本会话偏好（compact 换代不清：偏好随线走）。 */
func (h *Store) SetPrefs(p Prefs) {
	h.mu.Lock()
	h.prefs = p
	h.mu.Unlock()
}

/* SetPrev 记录 compact 链引用（compact hook 在切新会话时调用）。 */
func (h *Store) SetPrev(oldID, summary string) {
	h.mu.Lock()
	h.prevID, h.prevSum = oldID, summary
	h.mu.Unlock()
}

/* PrevID 返回 compact 链上一会话 ID（空 = 本会话非压缩产物）。 */
func (h *Store) PrevID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prevID
}

/* LastOutputAt 返回最近一次输出时间戳（毫秒，0 未知）。 */
func (h *Store) LastOutputAt() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

/* SetLastOutputAt 更新最近输出时间。 */
func (h *Store) SetLastOutputAt(t int64) {
	h.mu.Lock()
	h.last = t
	h.mu.Unlock()
}

func (h *Store) Name() string { return "sessionstore" }

/* OnStart 记录本轮所属会话（compact 在 OnEnd 轮内切库时，用量仍归旧库口径——不记入新库）。 */
func (h *Store) OnStart(_ context.Context, _ *types.LoopState) error {
	h.mu.Lock()
	h.runID = h.id
	h.mu.Unlock()
	return nil
}

/*
OnEnd 持久化本轮：新消息追加进 trace.jsonl，状态覆盖写 session.json
（MergeFull 输出恒等于 prev 的纯尾部追加，diff 尾部即本轮新增）。
*/
func (h *Store) OnEnd(ctx context.Context, state *types.LoopState) error {
	h.mu.Lock()
	id := h.id
	snap, sys, tool := h.snap, h.sys, h.tool
	last, prevID, prevSum := h.last, h.prevID, h.prevSum
	edge, lineRoot, title := h.edge, h.lineRoot, h.title
	h.mu.Unlock()

	fork := state.ForkID != ""
	prev := LoadMessages(ctx, h.fsys, id, state.ForkID)
	full := MergeFull(prev, state)
	msgs := StripSystem(full)
	if fork && state.SeedLen > 0 && state.SeedLen <= len(msgs) {
		// SeedLen 含 system（fork.go 语义），stripSystem 后数组少 1：
		// 起点 -1 才不会把 seed 后首条（fork 任务 input）剥掉
		msgs = msgs[state.SeedLen-1:]
	}
	if len(msgs) < len(prev) {
		// 视图回缩：不追加（不改写已有行）
		msgs = prev
		state.Metadata["sessionstore_error"] = "round shrank history; append skipped"
	} else if len(msgs) > len(prev) {
		if err := AppendMessages(ctx, h.fsys, id, state.ForkID, msgs[len(prev):]); err != nil {
			state.Metadata["sessionstore_error"] = err.Error()
		}
	}

	// session 名称：已命名沿用；未命名（归档新代起步）按本代首条真实
	// user 命名（FirstUserTitle 跳过 marker/end_reason/agent_status 注入）
	if title == "" && !fork {
		if t := FirstUserTitle(msgs); t != "未命名话题" {
			title = t
		}
	}
	if title != "" {
		h.mu.Lock()
		h.title = title // 命名后固定，后续落盘沿用
		h.mu.Unlock()
	}

	h.mu.Lock()
	prefs := h.prefs
	h.mu.Unlock()
	out := SessionSnap{
		ID:           id,
		CreatedAt:    state.StartedAt.UnixMilli(),
		Title:        title,
		Input:        state.Input,
		Messages:     msgs,
		MsgCount:     len(msgs),
		Tools:        toolNames(state),
		Iterations:   state.Iteration,
		StopReason:   string(state.StopReason),
		StartedAt:    state.StartedAt,
		EndedAt:      state.EndedAt,
		LastOutputAt: last,
		Snapshot:     snap,
		LineRoot:     lineRoot,
	}
	if !fork && h.runID == id { // 主循环且本轮未切库：累计用量与水位（fork 只存增量；compact 切库轮的用量不计入新库）
		h.mu.Lock()
		h.usage.Add(state.Usage)
		usage := h.usage
		h.mu.Unlock()
		out.Usage = usage
		out.CtxTokens, out.CtxWindow = h.CtxInfo()
	}
	if sys != nil {
		base, summary := sys.Parts()
		out.SystemBase, out.SummaryBlock = base, summary
		out.SystemGuides = sys.Guides()
		out.SystemPrompt = finalSystem(state, sys)
	}
	if tool != "" {
		out.Model = tool
	}
	if !fork {
		// 向上边：compact 的 SetPrev 是一种边（目标=旧库，seed=compress），
		// 优先于恢复时注入的 edge（两者在 compress 恢复场景下同值）。
		if prevID != "" {
			edge = SnapEdge{TargetID: prevID, SeedKind: "compress"}
		}
		if edge.SeedKind == "" {
			edge.SeedKind = "new"
		}
		out.TargetID, out.Anchor, out.SeedKind, out.ForkedFrom = edge.TargetID, edge.Anchor, edge.SeedKind, edge.ForkedFrom
		if edge.SeedKind == "compress" && edge.TargetID != "" {
			out.CompactSummary = prevSum
		}
	}
	if fork {
		out.ID = state.ForkID
		// 分身列表摘要要最终回答：落盘时顺手存下，后续列表不再扫 trace
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Role == types.RoleAssistant {
				out.ForkAnswer = msgs[i].Content
				break
			}
		}
	}

	// 状态覆盖写（Messages 不入 json）：marshal 失败时清洗消息里非法
	// RawMessage 重试一次——"状态即消息"优先于保真
	out.Messages = nil
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		sanitizeMsgArgs(msgs)
		data, err = json.MarshalIndent(out, "", "  ")
	}
	if err != nil {
		state.Metadata["sessionstore_error"] = err.Error()
		return nil
	}
	path := SessionsDir + "/" + id + "/session.json"
	if fork {
		path = SessionsDir + "/" + id + "/forks/" + state.ForkID + "/session.json"
	}
	if err := h.fsys.Write(context.Background(), path, data); err != nil {
		state.Metadata["sessionstore_error"] = err.Error()
	}
	/* 偏好独立于快照落盘：继承来的偏好（没手动切过）也要在轮末持久化 */
	if !fork {
		_ = SavePrefs(context.Background(), h.fsys, id, prefs)
	}
	return nil
}

/* sanitizeMsgArgs 就地把消息里不可 marshal 的工具参数替换为合法占位（原样内容截断保留在预览里）。 */
func sanitizeMsgArgs(msgs []types.Message) {
	for i := range msgs {
		for j := range msgs[i].ToolCalls {
			if tc := &msgs[i].ToolCalls[j]; !json.Valid(tc.Args) {
				tc.Args = provutil.SafeArgs(tc.Args)
			}
		}
	}
}

/* msgLine 是 trace.jsonl 里的消息行（与 span 行以 kind 区分）。 */
type msgLine struct {
	Kind    string        `json:"kind"`
	Message types.Message `json:"message"`
}

/* tracePath 是会话内容档案路径（fork 增量在 forks/ 子目录）。 */
func tracePath(id, forkID string) string {
	if forkID != "" {
		return SessionsDir + "/" + id + "/forks/" + forkID + "/trace.jsonl"
	}
	return SessionsDir + "/" + id + "/trace.jsonl"
}

/* AppendMessages 把消息行追加进 trace.jsonl。 */
func AppendMessages(ctx context.Context, fsys AppendFS, id, forkID string, msgs []types.Message) error {
	var b bytes.Buffer
	for i := range msgs {
		line, err := json.Marshal(msgLine{Kind: "message", Message: msgs[i]})
		if err != nil {
			sanitizeMsgArgs(msgs[i : i+1])
			line, err = json.Marshal(msgLine{Kind: "message", Message: msgs[i]})
			if err != nil {
				continue
			}
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if b.Len() == 0 {
		return nil
	}
	return fsys.Append(ctx, tracePath(id, forkID), b.Bytes())
}

/* LoadMessages 读回会话消息（无文件返回 nil）。 */
func LoadMessages(ctx context.Context, fsys fs.FileSystem, id, forkID string) []types.Message {
	data, err := fsys.Read(ctx, tracePath(id, forkID))
	if err != nil {
		return nil
	}
	var out []types.Message
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		// 消息行与 span 行同文件：一次解码即可判类（两趟会在长会话上翻倍）
		var ml msgLine
		if json.Unmarshal(line, &ml) == nil && ml.Kind == "message" {
			out = append(out, ml.Message)
		}
	}
	return out
}

/* CountMessages 统计 trace.jsonl 里的消息行数（只认行首结构前缀，不解析消息体）。 */
func CountMessages(ctx context.Context, fsys fs.FileSystem, id string) int {
	data, err := fsys.Read(ctx, tracePath(id, ""))
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		// 序列化时 kind 恒为首字段；嵌套在工具参数里的同名字串不算
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte(`{"kind":"message"`)) {
			n++
		}
	}
	return n
}

/* toolNames 从注册表提取本轮全部工具名。 */
func toolNames(state *types.LoopState) []string {
	tools := state.Tools.List()
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Name())
	}
	return out
}

/*
finalSystem 取本轮实际发给模型的 system 全文：base+身份+摘要之外，引擎

收集的 Guide 附录（系统环境与各 tool-guide）拼在消息本体上而不在
SysPrompt 渲染值里——回顾要看到完整 system 必须取消息。异常缺席时回退。
*/
func finalSystem(state *types.LoopState, sys *SysPrompt) string {
	if len(state.Messages) > 0 && state.Messages[0].Role == types.RoleSystem {
		return state.Messages[0].Content
	}
	return sys.Prompt()
}

/*
	StripSystem 剥离 system 消息（system 由 SysPrompt 单独 pin；

GET /sessions 响应与盘上快照共用此基准，分叉对位）。
*/
func StripSystem(msgs []types.Message) []types.Message {
	out := make([]types.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != types.RoleSystem {
			out = append(out, m)
		}
	}
	return out
}

/* NewSessionID 生成短随机会话 ID。 */
func NewSessionID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b)
}

/* DecisionRecord 是一条已回传的人机决策（审批/回答/规划处置）持久化记录。 */
type DecisionRecord struct {
	CallID     string `json:"callId"`
	Kind       string `json:"kind"` // approve | ask | plan
	Resolution string `json:"resolution"`
	Ts         int64  `json:"ts"`
}

/* AppendDecision 追加决策记录（sessions/<id>/decisions.jsonl，失败记日志不阻塞轮）。 */
func AppendDecision(ctx context.Context, fsys AppendFS, id string, r DecisionRecord) {
	if r.CallID == "" || id == "" {
		return
	}
	data, _ := json.Marshal(r)
	if err := fsys.Append(ctx, SessionsDir+"/"+id+"/decisions.jsonl", append(data, '\n')); err != nil {
		log.Printf("决策记录追加失败（%s）: %v", id, err)
	}
}

/* LoadDecisions 读回会话的全部决策记录（无文件返回 nil）。 */
func LoadDecisions(ctx context.Context, fsys fs.FileSystem, id string) []DecisionRecord {
	data, err := fsys.Read(ctx, SessionsDir+"/"+id+"/decisions.jsonl")
	if err != nil {
		return nil
	}
	var out []DecisionRecord
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r DecisionRecord
		if json.Unmarshal(line, &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

/* LoadSnap 读取指定会话快照：session.json 状态 + trace.jsonl 消息行合成。 */
func LoadSnap(ctx context.Context, fsys fs.FileSystem, id string) (*SessionSnap, error) {
	s, err := LoadSnapMeta(ctx, fsys, id)
	if err != nil {
		return nil, err
	}
	s.Messages = LoadMessages(ctx, fsys, id, "")
	return s, nil
}

/* LoadSnapMeta 只读 session.json 状态，不解析 trace 消息档案（会话树等只看元数据的场景）。 */
func LoadSnapMeta(ctx context.Context, fsys fs.FileSystem, id string) (*SessionSnap, error) {
	data, err := fsys.Read(ctx, SessionsDir+"/"+id+"/session.json")
	if err != nil {
		return nil, fmt.Errorf("sessionstore: load %s: %w", id, err)
	}
	var s SessionSnap
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("sessionstore: decode %s: %w", id, err)
	}
	return &s, nil
}

/*
RepairForkSnap 补齐 fork 分支缺失的前缀档案：fork 开新线时复制的前缀
只存内存（session.json 不落消息，trace.jsonl 当时不建），重启后
LoadSnap 合成出空历史。这里沿 TargetID→Anchor 回源复制（源可能是同样
的空 fork，递归处理），补写 trace 后内存态同步可用；trace 已有内容的
正常 fork 原样返回（前缀首轮已随消息落盘，无需修）。
*/
func RepairForkSnap(ctx context.Context, fsys AppendFS, snap *SessionSnap) *SessionSnap {
	if snap.SeedKind != "fork" || snap.TargetID == "" || snap.Anchor <= 0 || len(snap.Messages) > 0 {
		return snap
	}
	src, err := LoadSnap(ctx, fsys, snap.TargetID)
	if err != nil {
		return snap
	}
	src = RepairForkSnap(ctx, fsys, src)
	if snap.Anchor > len(src.Messages) {
		return snap // 源也没了或锚点越界：退化为现状，不挡加载
	}
	prefix := append([]types.Message(nil), src.Messages[:snap.Anchor]...)
	if err := AppendMessages(ctx, fsys, snap.ID, "", prefix); err != nil {
		return snap // 落盘失败不挡本次加载（下次再修）
	}
	snap.Messages = prefix
	return snap
}

/*
SaveSnap 写回会话状态（sessions/<snap.ID>/session.json；Messages 在 trace.jsonl，不在此写）。
带 Messages 的快照顺手补 MsgCount（旧快照字段缺失时）。
*/
func SaveSnap(ctx context.Context, fsys fs.FileSystem, s *SessionSnap) error {
	if s.MsgCount == 0 && s.Messages != nil {
		s.MsgCount = len(s.Messages)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsys.Write(ctx, SessionsDir+"/"+s.ID+"/session.json", data)
}

/* PrefsPath 是会话偏好的独立落盘位置（与 session.json 分开，避免轮末状态写回与输入框切换互相覆盖）。 */
func PrefsPath(id string) string {
	return SessionsDir + "/" + id + "/prefs.json"
}

/*
LoadPrefs 读会话偏好；文件不存在（旧会话/尚未切换过）返回 ok=false，
调用方回落到 session.json 里随快照保存的同名字段。
*/
func LoadPrefs(ctx context.Context, fsys fs.FileSystem, id string) (Prefs, bool) {
	data, err := fsys.Read(ctx, PrefsPath(id))
	if err != nil {
		return Prefs{}, false
	}
	var p Prefs
	if json.Unmarshal(data, &p) != nil {
		return Prefs{}, false
	}
	return p, true
}

/*
SavePrefs 立即写会话偏好（输入框切换后不等到下一轮）。独立文件，
空白分支也能落盘；轮末 OnEnd 仍会把偏好抄进 session.json 作为兼容备份。
*/
func SavePrefs(ctx context.Context, fsys fs.FileSystem, id string, p Prefs) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return fsys.Write(ctx, PrefsPath(id), data)
}

/* ForkSummary 是 fork 分身的列表摘要（历史重建 fork 卡片用）。 */
type ForkSummary struct {
	ID         string `json:"id"`
	Task       string `json:"task"`                 // 剥掉包装前缀的任务描述
	Answer     string `json:"answer,omitempty"`     // 最终回答
	StopReason string `json:"stopReason,omitempty"` // 空 = 正常完成
	Iterations int    `json:"iterations"`
}

/*
ListForks 返回主会话全部 fork 摘要，按 forkID 序号升序（与主库
task 调用顺序一致，前端据此把卡片插到对应工具块之后）。
存档均为已结束的分身（OnEnd 落盘），运行中的分身由实时事件重建。
*/
func ListForks(ctx context.Context, fsys fs.FileSystem, id string) []ForkSummary {
	entries, err := fsys.List(ctx, SessionsDir+"/"+id+"/forks")
	if err != nil || len(entries) == 0 {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir {
			names = append(names, e.Name)
		}
	}
	sort.Strings(names)
	out := make([]ForkSummary, 0, len(names))
	for _, name := range names {
		// 摘要只要状态与最终回答：不整档解码分身消息（分身多的长会话历史加载变快）
		snap, err := LoadForkMeta(ctx, fsys, id, name)
		if err != nil {
			continue
		}
		answer := snap.ForkAnswer
		if answer == "" {
			// 旧分身快照没有存回答：从档案尾部补读
			answer = lastAssistantContent(ctx, fsys, id, name)
		}
		out = append(out, ForkSummary{
			ID:         snap.ID,
			Task:       strings.TrimPrefix(snap.Input, task.TaskInputPrefix),
			Answer:     answer,
			StopReason: snap.StopReason,
			Iterations: snap.Iterations,
		})
	}
	return out
}

/* forkMetaPath 返回分身状态文件路径（fid 只允许目录名，防路径穿越）。 */
func forkMetaPath(id, fid string) (string, error) {
	if fid == "" || strings.Contains(fid, "/") || strings.Contains(fid, "\\") || strings.Contains(fid, "..") {
		return "", fmt.Errorf("sessionstore: bad fork id %q", fid)
	}
	return SessionsDir + "/" + id + "/forks/" + fid + "/session.json", nil
}

/* LoadFork 读取 fork 分身快照（状态 + forks/ 子目录的增量消息行）。 */
func LoadFork(ctx context.Context, fsys fs.FileSystem, id, fid string) (*SessionSnap, error) {
	s, err := LoadForkMeta(ctx, fsys, id, fid)
	if err != nil {
		return nil, err
	}
	s.Messages = LoadMessages(ctx, fsys, id, fid)
	return s, nil
}

/* LoadForkMeta 只读分身状态（不解析增量消息档案）。 */
func LoadForkMeta(ctx context.Context, fsys fs.FileSystem, id, fid string) (*SessionSnap, error) {
	path, err := forkMetaPath(id, fid)
	if err != nil {
		return nil, err
	}
	data, err := fsys.Read(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("sessionstore: load fork %s/%s: %w", id, fid, err)
	}
	var s SessionSnap
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("sessionstore: decode fork %s/%s: %w", id, fid, err)
	}
	return &s, nil
}

/*
lastAssistantContent 从档案尾部向前找最后一条 assistant 正文（摘要用，不解析历史其余行）。
Message 序列化时 role 为首字段，行首前缀即判类。
*/
func lastAssistantContent(ctx context.Context, fsys fs.FileSystem, id, forkID string) string {
	data, err := fsys.Read(ctx, tracePath(id, forkID))
	if err != nil {
		return ""
	}
	lines := bytes.Split(data, []byte("\n"))
	prefix := []byte(`{"kind":"message","message":{"role":"assistant",`)
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if !bytes.HasPrefix(line, prefix) {
			continue
		}
		var ml msgLine
		if json.Unmarshal(line, &ml) == nil {
			return ml.Message.Content
		}
	}
	return ""
}

/* ListMain 返回主会话 ID 清单（只认 sessions/ 下的目录项）。 */
func ListMain(ctx context.Context, fsys fs.FileSystem) ([]string, error) {
	entries, err := fsys.List(ctx, SessionsDir)
	if err != nil {
		return nil, nil // 目录不存在视为无会话
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir && !strings.Contains(e.Name, "-task-") {
			ids = append(ids, e.Name)
		}
	}
	return ids, nil
}

/* LatestMainSnap 返回最近修改且未封存的主会话快照（无则 nil）。 */
func LatestMainSnap(ctx context.Context, fsys fs.FileSystem) *SessionSnap {
	ids, _ := ListMain(ctx, fsys)
	type cand struct {
		id string
		mt int64
	}
	cands := make([]cand, 0, len(ids))
	for _, id := range ids {
		if fi, err := os.Stat(filepath.Join(SessionsDir, id, "session.json")); err == nil {
			cands = append(cands, cand{id, fi.ModTime().UnixMilli()})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].mt > cands[j].mt })
	for _, c := range cands {
		// 先看元数据挑候选：封存世代不重读消息档案
		meta, err := LoadSnapMeta(ctx, fsys, c.id)
		if err != nil || meta.Archived {
			continue
		}
		if snap, err := LoadSnap(ctx, fsys, c.id); err == nil && !snap.Archived {
			return snap
		}
	}
	return nil
}
