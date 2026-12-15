/*
cuagate 是电脑操作（computer use）的权限闸：拦截 computer 工具调用，
未加白/需审批时发 cua.request 事件并阻塞，等用户在时间线确认卡上回应。

与 approve hook 同构（事件 + channel 阻塞，中断/恢复对引擎透明），但不
使用通用的工具审批卡——电脑操作的授权卡要展示应用与动作，并在同意后
把该应用记入本会话已授权列表（下次同应用免卡）。

判定是否要拦（needs）由装配层注入：会话审批三档 + 安全页 computer 规则
（白名单/黑名单按应用 exe 名匹配）。list_windows / screen / clipboard_get /
clipboard_set 不带 app，恒放行。
*/
package hooks

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/xuanlv2002/ezloop/event"
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"
)

/* EventCuaRequest 是电脑操作授权请求事件（Data 为 *types.ToolCall，前端解析 Args）。 */
const EventCuaRequest = event.EventType("cua.request")

/* CuaToolName 是电脑操作工具名（tools 包依赖 hooks，这里不能反向引用）。 */
const CuaToolName = "computer"

/*
	CuaDecision 是对一次电脑操作授权请求的回应。CallID 留空视为回应当前请求。

Action 三选一：CuaActionSession（同意，仅本会话生效）/ CuaActionWhitelist
（同意，并把应用加入安全页全局白名单）/ CuaActionDeny（拒绝）。
*/
type CuaDecision struct {
	CallID string
	Action string
	Reason string // 拒绝时的理由（原样交回模型）
}

/* 电脑操作审批卡的三个处置动作。 */
const (
	CuaActionSession   = "session"   // 同意，本会话生效（应用记入 cuaApps，同应用本会话下次免卡）
	CuaActionWhitelist = "whitelist" // 同意，并加入安全页全局白名单（computer 规则变白名单 + 该应用）
	CuaActionDeny      = "deny"      // 拒绝，理由交回模型
)

/* CuaGate 是电脑操作权限闸 hook。 */
type CuaGate struct {
	mu        sync.Mutex
	waiters   map[string]chan CuaDecision
	needs     func(action, app string) bool    // 该调用是否需用户批准（装配层注入，实时读安全页规则）
	onApprove func(app string, whitelist bool) // 同意后记授权：whitelist=true 加全局白名单，false 仅本会话
}

/*
NewCuaGate 创建 hook 并返回决策 channel 的发送端。
决策必须从其他 goroutine 发送（与 approve.New 同理），同步发送会死锁。
needs 为 nil 时全部放行；onApprove 为 nil 时只放行不记授权。
*/
func NewCuaGate(needs func(action, app string) bool, onApprove func(app string, whitelist bool)) (*CuaGate, chan<- CuaDecision) {
	ch := make(chan CuaDecision)
	h := &CuaGate{waiters: map[string]chan CuaDecision{}, needs: needs, onApprove: onApprove}
	go h.route(ch)
	return h, ch
}

func (h *CuaGate) Name() string { return "cuagate" }

/* OnToolStart 只拦 computer；list_windows 与不需要批准的调用原样放行。 */
func (h *CuaGate) OnToolStart(ctx context.Context, state *types.LoopState, call *types.ToolCall) (hook.Action, error) {
	if call.Name != CuaToolName {
		return hook.Proceed, nil
	}
	var a struct {
		Action string `json:"action"`
		App    string `json:"app"`
	}
	_ = json.Unmarshal(call.Args, &a)
	action := strings.TrimSpace(a.Action)
	switch action {
	case "list_windows", "screen", "clipboard_get", "clipboard_set":
		return hook.Proceed, nil // 清单、整屏截图、剪贴板：不带 app，只读/无应用目标，恒免审（同 list_windows）
	}
	if action == "" {
		return hook.Proceed, nil
	}
	app := strings.ToLower(strings.TrimSpace(a.App))
	if h.needs == nil || !h.needs(action, app) {
		return hook.Proceed, nil
	}
	state.EmitEvent(EventCuaRequest, call)
	d, ok := h.await(ctx, call.ID)
	if !ok {
		return hook.Skip(""), ctx.Err()
	}
	switch d.Action {
	case CuaActionSession, CuaActionWhitelist:
		if h.onApprove != nil && app != "" {
			h.onApprove(app, d.Action == CuaActionWhitelist)
		}
		return hook.Proceed, nil
	}
	msg := "用户没有同意该电脑操作"
	if r := strings.TrimSpace(d.Reason); r != "" {
		msg += "，理由：" + r
	}
	return hook.Skip(msg + "。请向用户说明情况或改用其他办法完成任务；不要绕过拦截反复重试同一操作。"), nil
}

/* await 阻塞取本 call 的决策；ctx 取消返回 false。 */
func (h *CuaGate) await(ctx context.Context, callID string) (CuaDecision, bool) {
	ch := make(chan CuaDecision, 1)
	h.mu.Lock()
	h.waiters[callID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.waiters, callID)
		h.mu.Unlock()
	}()
	select {
	case d := <-ch:
		return d, true
	case <-ctx.Done():
		return CuaDecision{}, false
	}
}

/* route 把共享 channel 上收到的决策按 CallID 投给对应等待者。 */
func (h *CuaGate) route(ch <-chan CuaDecision) {
	for d := range ch {
		h.mu.Lock()
		w := h.waiters[d.CallID]
		if w == nil && d.CallID == "" && len(h.waiters) == 1 {
			for _, only := range h.waiters {
				w = only
			}
		}
		h.mu.Unlock()
		if w == nil {
			continue // 轮已结束或 callID 对不上：丢弃过期决策
		}
		select {
		case w <- d:
		default: // 同一请求已有决策在途
		}
	}
}
