package hooks

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"
)

func cuaCall(id, action, app string) *types.ToolCall {
	args, _ := json.Marshal(map[string]any{"action": action, "app": app, "x": 1, "y": 1})
	return &types.ToolCall{ID: id, Name: CuaToolName, Args: args}
}

/* runGateCall 在 goroutine 里跑 OnToolStart，稍等等待者登记后再投递决策。 */
func runGateCall(t *testing.T, h *CuaGate, ch chan<- CuaDecision, call *types.ToolCall, d CuaDecision) (hook.Action, error) {
	t.Helper()
	type res struct {
		act hook.Action
		err error
	}
	done := make(chan res, 1)
	go func() {
		act, err := h.OnToolStart(context.Background(), newTestState(nil), call)
		done <- res{act, err}
	}()
	time.Sleep(20 * time.Millisecond)
	ch <- d
	select {
	case r := <-done:
		return r.act, r.err
	case <-time.After(2 * time.Second):
		t.Fatal("OnToolStart 未在 2s 内返回")
		return hook.Action{}, nil
	}
}

/* TestCuaGateTakeoverAndApps：active 必确认；接管后只读放行；有副作用动作看白名单（needsApp）与 session 授权。 */
func TestCuaGateTakeoverAndApps(t *testing.T) {
	var events []string
	// needsApp：只有 notepad.exe 在白名单（免确认）；wechat.exe 需确认
	h, ch := NewCuaGate(
		func(action, app string) bool { return app != "notepad.exe" },
		func(app string, wl bool) { events = append(events, app) },
		func(active bool, app string) { events = append(events, "takeover:"+app) },
	)
	state := newTestState(nil)

	// 未接管：操作动作返回「尚未接管电脑」
	act, err := h.OnToolStart(context.Background(), state, cuaCall("c0", "click", "notepad.exe"))
	if err != nil || act.Kind != hook.KindSkip || !strings.Contains(act.Result, "尚未接管电脑") {
		t.Fatalf("未接管应被拦: %v %+v", err, act)
	}
	// active 拒绝 → 不进入接管态
	act, err = runGateCall(t, h, ch, cuaCall("c1", "active", ""), CuaDecision{CallID: "c1", Action: CuaActionDeny, Reason: "先别"})
	if err != nil || act.Kind != hook.KindSkip || !strings.Contains(act.Result, "先别") || h.Active() {
		t.Fatalf("active deny: %+v active=%v", act, h.Active())
	}
	// active 同意 → 进入接管态
	act, err = runGateCall(t, h, ch, cuaCall("c2", "active", "notepad.exe"), CuaDecision{CallID: "c2", Action: CuaActionApprove})
	if err != nil || act.Kind != hook.KindProceed || !h.Active() {
		t.Fatalf("active approve: %+v active=%v", act, h.Active())
	}
	// 只读动作直接放行
	if act, err := h.OnToolStart(context.Background(), state, cuaCall("c3", "screenshot", "wechat.exe")); err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("只读应放行: %+v", act)
	}
	// 白名单内应用（needsApp=false）直接放行
	if act, err := h.OnToolStart(context.Background(), state, cuaCall("c4", "click", "notepad.exe")); err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("白名单应用应放行: %+v", act)
	}
	// 白名单外应用 → 弹卡；选 session → 本会话后续免卡
	act, err = runGateCall(t, h, ch, cuaCall("c5", "click", "wechat.exe"), CuaDecision{CallID: "c5", Action: CuaActionSession})
	if err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("session approve: %+v", act)
	}
	if act, err := h.OnToolStart(context.Background(), state, cuaCall("c6", "type", "wechat.exe")); err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("会话授权后应放行: %+v", act)
	}
	// 另一个白名单外应用 → 拒绝
	act, err = runGateCall(t, h, ch, cuaCall("c7", "click", "qq.exe"), CuaDecision{CallID: "c7", Action: CuaActionDeny, Reason: "不要"})
	if err != nil || act.Kind != hook.KindSkip || !strings.Contains(act.Result, "不要") {
		t.Fatalf("deny: %+v", act)
	}
	// whitelist 选项 → onApprove(app, true)
	act, err = runGateCall(t, h, ch, cuaCall("c8", "click", "vlc.exe"), CuaDecision{CallID: "c8", Action: CuaActionWhitelist})
	if err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("whitelist approve: %+v", act)
	}
	if len(events) == 0 || events[len(events)-1] != "vlc.exe" {
		t.Fatalf("onApprove 未收到 vlc.exe: %v", events)
	}
	// cancel 退出接管；之后动作被拦
	if act, err := h.OnToolStart(context.Background(), state, cuaCall("c9", "cancel", "")); err != nil || act.Kind != hook.KindProceed || h.Active() {
		t.Fatalf("cancel: %+v active=%v", act, h.Active())
	}
	if act, err := h.OnToolStart(context.Background(), state, cuaCall("c10", "click", "notepad.exe")); err != nil || act.Kind != hook.KindSkip {
		t.Fatalf("cancel 后应被拦: %+v", act)
	}
	// 再接管 → OnEnd 退出接管
	_, _ = runGateCall(t, h, ch, cuaCall("c11", "active", ""), CuaDecision{CallID: "c11", Action: CuaActionApprove})
	if !h.Active() {
		t.Fatal("应进入接管态")
	}
	_ = h.OnEnd(context.Background(), state)
	if h.Active() {
		t.Fatal("OnEnd 应退出接管态")
	}
}

/* TestCuaGateDeactivateLikeCancel：用户按 Esc 走 Deactivate → 等同 action=cancel：
   退出接管态、通知 onTakeover(false)，本轮不取消；之后动作返回尚未接管。 */
func TestCuaGateDeactivateLikeCancel(t *testing.T) {
	var lastActive bool
	takeovers := 0
	h, ch := NewCuaGate(nil, nil, func(active bool, _ string) {
		takeovers++
		lastActive = active
	})
	state := newTestState(nil)
	if _, err := runGateCall(t, h, ch, cuaCall("d1", "active", ""), CuaDecision{CallID: "d1", Action: CuaActionApprove}); err != nil {
		t.Fatal(err)
	}
	if !h.Active() {
		t.Fatal("应进入接管态")
	}
	h.Deactivate()
	if h.Active() || lastActive {
		t.Fatalf("Deactivate 应退出接管并通知 onTakeover(false)：active=%v last=%v", h.Active(), lastActive)
	}
	if takeovers != 2 {
		t.Fatalf("onTakeover 次数=%d, want 2", takeovers)
	}
	act, err := h.OnToolStart(context.Background(), state, cuaCall("d2", "click", "notepad.exe"))
	if err != nil || act.Kind != hook.KindSkip || !strings.Contains(act.Result, "尚未接管电脑") {
		t.Fatalf("Deactivate 后动作应被拦: %v %+v", err, act)
	}
	// 幂等：再次 Deactivate 不重复通知
	h.Deactivate()
	if takeovers != 2 {
		t.Fatalf("二次 Deactivate 不应重复通知: %d", takeovers)
	}
}

/* TestCuaGateOtherTool：其他工具原样放行。 */
func TestCuaGateOtherTool(t *testing.T) {
	h, _ := NewCuaGate(nil, nil, nil)
	act, err := h.OnToolStart(context.Background(), newTestState(nil), &types.ToolCall{ID: "c4", Name: "terminal", Args: json.RawMessage(`{"command":"ls"}`)})
	if err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("其他工具应放行: act=%v err=%v", act, err)
	}
}

/* TestCuaGateCtxCancel：用户停止轮次时等待立刻结束。 */
func TestCuaGateCtxCancel(t *testing.T) {
	h, _ := NewCuaGate(nil, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	act, err := h.OnToolStart(ctx, newTestState(nil), cuaCall("c6", "active", ""))
	if err == nil {
		t.Fatalf("expect ctx error")
	}
	if act.Kind != hook.KindSkip {
		t.Fatalf("expect skip on cancel, got %v", act.Kind)
	}
}
