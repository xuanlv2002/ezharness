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

/*
runGateCall 在 goroutine 里跑 OnToolStart，稍等等待者登记后再投递决策
（决策先于等待到达会被当过期丢弃，与线上语义一致）。
*/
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

/* TestCuaGateApproveSession：本会话同意 → 放行，记授权时 whitelist=false（应用名归一）。 */
func TestCuaGateApproveSession(t *testing.T) {
	var granted []string
	var wl bool
	h, ch := NewCuaGate(func(action, app string) bool { return true }, func(app string, whitelist bool) { granted = append(granted, app); wl = whitelist })
	act, err := runGateCall(t, h, ch, cuaCall("c1", "click", "NotePad.exe"), CuaDecision{CallID: "c1", Action: CuaActionSession})
	if err != nil {
		t.Fatalf("OnToolStart: %v", err)
	}
	if act.Kind != hook.KindProceed {
		t.Fatalf("expect proceed, got %v", act.Kind)
	}
	if len(granted) != 1 || granted[0] != "notepad.exe" || wl {
		t.Fatalf("granted = %v whitelist=%v", granted, wl)
	}
}

/* TestCuaGateApproveWhitelist：加入白名单并同意 → 放行，记授权时 whitelist=true。 */
func TestCuaGateApproveWhitelist(t *testing.T) {
	var granted []string
	var wl bool
	h, ch := NewCuaGate(func(action, app string) bool { return true }, func(app string, whitelist bool) { granted = append(granted, app); wl = whitelist })
	act, err := runGateCall(t, h, ch, cuaCall("c1b", "click", "wechat.exe"), CuaDecision{CallID: "c1b", Action: CuaActionWhitelist})
	if err != nil {
		t.Fatalf("OnToolStart: %v", err)
	}
	if act.Kind != hook.KindProceed {
		t.Fatalf("expect proceed, got %v", act.Kind)
	}
	if len(granted) != 1 || granted[0] != "wechat.exe" || !wl {
		t.Fatalf("granted = %v whitelist=%v", granted, wl)
	}
}

/* TestCuaGateReject：拒绝短路调用，理由进工具结果，不记授权。 */
func TestCuaGateReject(t *testing.T) {
	granted := false
	h, ch := NewCuaGate(func(action, app string) bool { return true }, func(app string, whitelist bool) { granted = true })
	act, err := runGateCall(t, h, ch, cuaCall("c2", "click", "wechat.exe"), CuaDecision{CallID: "c2", Action: CuaActionDeny, Reason: "别动微信"})
	if err != nil {
		t.Fatalf("OnToolStart: %v", err)
	}
	if act.Kind != hook.KindSkip {
		t.Fatalf("expect skip, got %v", act.Kind)
	}
	if !strings.Contains(act.Result, "别动微信") || !strings.Contains(act.Result, "不要绕过拦截") {
		t.Fatalf("skip result = %q", act.Result)
	}
	if granted {
		t.Fatal("拒绝不应记授权")
	}
}

/* TestCuaGateBypass：不需要批准 / 无 app 的只读动作（list_windows、screen、剪贴板）/ 其他工具 → 直接放行，不阻塞。 */
func TestCuaGateBypass(t *testing.T) {
	called := false
	h, _ := NewCuaGate(func(action, app string) bool { called = true; return true }, nil)
	state := newTestState(nil)
	for _, c := range []*types.ToolCall{
		cuaCall("c3", "list_windows", ""),
		cuaCall("c3b", "clipboard_get", ""),
		cuaCall("c3c", "clipboard_set", ""),
		cuaCall("c3d", "screen", ""),
		{ID: "c4", Name: "terminal", Args: json.RawMessage(`{"command":"ls"}`)},
	} {
		act, err := h.OnToolStart(context.Background(), state, c)
		if err != nil || act.Kind != hook.KindProceed {
			t.Fatalf("%s/%s: act=%v err=%v", c.Name, c.ID, act, err)
		}
	}
	if called {
		t.Fatal("list_windows / screen / 剪贴板 / 其他工具不应调 needs")
	}
	// needs=false（无审批档 / 白名单内 / 已授权）→ 直接放行
	h2, _ := NewCuaGate(func(action, app string) bool { return false }, nil)
	act, err := h2.OnToolStart(context.Background(), state, cuaCall("c5", "click", "notepad.exe"))
	if err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("needs=false: act=%v err=%v", act, err)
	}
}

/* TestCuaGateCtxCancel：用户停止轮次时等待立刻结束。 */
func TestCuaGateCtxCancel(t *testing.T) {
	h, _ := NewCuaGate(func(action, app string) bool { return true }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	act, err := h.OnToolStart(ctx, newTestState(nil), cuaCall("c6", "click", "notepad.exe"))
	if err == nil {
		t.Fatalf("expect ctx error")
	}
	if act.Kind != hook.KindSkip {
		t.Fatalf("expect skip on cancel, got %v", act.Kind)
	}
}
