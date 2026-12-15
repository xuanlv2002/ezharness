/*
cuagate 是电脑操作（computer use）的接管闸：computer 是一个「接管态」。

  - action=active：必弹「接管电脑」确认卡（用户同意才进入接管态）。
  - 接管态内：只读动作（list_windows/screenshot/elements/wait_for/ocr/clipboard_get）放行；
    有副作用的动作（click/drag/scroll/type/key/clipboard_set）按目标应用 exe 名判定：
      应用在白名单（安全页 computer 规则，或本会话已同意过）→ 直接放行；
      否则弹确认卡（仅本会话 / 加入白名单并同意 / 拒绝）。
  - action=cancel：模型主动结束接管 → 退出接管态。
  - 用户按 Esc：等同 action=cancel，退出接管态（本轮继续，不取消本轮）；
    之后 computer 动作返回「尚未接管电脑」，需重新 active。
  - 未接管时其他 action 直接返回「尚未接管电脑」。
  - 本轮结束（OnEnd）也退出接管态。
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

/* EventCuaRequest 是电脑操作确认请求事件（接管确认卡 / 应用授权卡；Data 为 *types.ToolCall，前端解析 Args）。 */
const EventCuaRequest = event.EventType("cua.request")

/* CuaToolName 是电脑操作工具名（tools 包依赖 hooks，这里不能反向引用）。 */
const CuaToolName = "computer"

/* CuaDecision 是对一次电脑操作确认的回应。CallID 留空视为回应当前请求。 */
type CuaDecision struct {
	CallID string
	Action string
	Reason string // 拒绝时的理由（原样交回模型）
}

/* 确认卡处置动作：接管卡用 approve/deny；应用授权卡用 session/whitelist/deny。 */
const (
	CuaActionApprove   = "approve"   // 接管电脑（接管卡）
	CuaActionSession   = "session"   // 同意，本会话生效（应用记入 granted，下次免卡）
	CuaActionWhitelist = "whitelist" // 同意，并加入安全页全局白名单
	CuaActionDeny      = "deny"      // 拒绝，理由交回模型
)

/* CuaGate 是电脑操作接管闸 hook（每个会话一个实例）。 */
type CuaGate struct {
	mu         sync.Mutex
	active     bool
	granted    map[string]bool              // 本会话已同意的应用（小写 exe 名）
	waiters    map[string]chan CuaDecision  // callID → 决策等待者
	needsApp   func(action, app string) bool // 该应用是否需弹确认卡（装配注入：看安全页白名单）
	onApprove  func(app string, whitelist bool)
	onTakeover func(active bool, app string) // 接管态变化（进入/退出；overlay + Esc 退出接管用）
}

/*
NewCuaGate 创建 hook 并返回决策 channel 的发送端（决策必须从其他 goroutine 发送）。
needsApp 为 nil 时所有应用免审；onApprove / onTakeover 可空。
*/
func NewCuaGate(needsApp func(action, app string) bool, onApprove func(app string, whitelist bool), onTakeover func(active bool, app string)) (*CuaGate, chan<- CuaDecision) {
	ch := make(chan CuaDecision)
	h := &CuaGate{
		granted: map[string]bool{}, waiters: map[string]chan CuaDecision{},
		needsApp: needsApp, onApprove: onApprove, onTakeover: onTakeover,
	}
	go h.route(ch)
	return h, ch
}

func (h *CuaGate) Name() string { return "cuagate" }

/* Active 报告本会话当前是否处于接管态。 */
func (h *CuaGate) Active() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.active
}

/*
Deactivate 结束接管态（用户按 Esc / action=cancel / 本轮结束）：通知接管变化
（overlay 隐藏、Esc 拦截解除），本轮继续。
*/
func (h *CuaGate) Deactivate() {
	h.mu.Lock()
	was := h.active
	h.active = false
	h.mu.Unlock()
	if was && h.onTakeover != nil {
		h.onTakeover(false, "")
	}
}

/* OnToolStart 是接管闸主体：接管卡、应用授权卡、未接管拦截都在这里。 */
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
	app := strings.ToLower(strings.TrimSpace(a.App))
	if action == "" {
		return hook.Proceed, nil
	}
	if action == "active" {
		if h.Active() {
			return hook.Skip("已处于电脑接管状态：直接调用其他 computer 动作即可（操作完成后 action=cancel 结束接管）。"), nil
		}
		state.EmitEvent(EventCuaRequest, call)
		d, ok := h.await(ctx, call.ID)
		if !ok {
			return hook.Skip(""), ctx.Err()
		}
		if d.Action == CuaActionApprove {
			h.mu.Lock()
			h.active = true
			h.mu.Unlock()
			if h.onTakeover != nil {
				h.onTakeover(true, app)
			}
			return hook.Proceed, nil
		}
		msg := "用户没有同意接管电脑"
		if r := strings.TrimSpace(d.Reason); r != "" {
			msg += "，理由：" + r
		}
		return hook.Skip(msg + "。请向用户说明情况或改用其他办法完成任务；不要绕过拦截反复请求接管。"), nil
	}
	if action == "cancel" {
		h.Deactivate()
		return hook.Proceed, nil
	}
	if !h.Active() {
		return hook.Skip("当前尚未接管电脑（或接管状态已断开，例如用户按了 Esc 退出）：请调用 computer action=active 重新请求接管（会弹确认卡等用户同意）。"), nil
	}
	/* 只读动作：接管态内恒放行（不涉及应用授权） */
	switch action {
	case "list_windows", "screenshot", "elements", "wait_for", "ocr", "clipboard_get":
		return hook.Proceed, nil
	}
	/* 有副作用的动作：目标应用须在同一白名单或本会话已同意 */
	if app == "" {
		return hook.Proceed, nil
	}
	h.mu.Lock()
	ok := h.granted[app]
	h.mu.Unlock()
	if ok || h.needsApp == nil || !h.needsApp(action, app) {
		return hook.Proceed, nil
	}
	state.EmitEvent(EventCuaRequest, call)
	d, ok2 := h.await(ctx, call.ID)
	if !ok2 {
		return hook.Skip(""), ctx.Err()
	}
	switch d.Action {
	case CuaActionSession, CuaActionWhitelist, CuaActionApprove:
		h.mu.Lock()
		h.granted[app] = true
		h.mu.Unlock()
		if h.onApprove != nil {
			h.onApprove(app, d.Action == CuaActionWhitelist)
		}
		return hook.Proceed, nil
	}
	msg := "用户没有同意操作该应用（" + app + "）"
	if r := strings.TrimSpace(d.Reason); r != "" {
		msg += "，理由：" + r
	}
	return hook.Skip(msg + "。请向用户说明情况或改用其他办法完成任务；不要绕过拦截反复重试同一操作。"), nil
}

/* OnEnd 本轮结束（正常/取消/出错）：退出接管态。会话授权（granted）保留在本 gate 实例上。 */
func (h *CuaGate) OnEnd(_ context.Context, _ *types.LoopState) error {
	h.Deactivate()
	return nil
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
