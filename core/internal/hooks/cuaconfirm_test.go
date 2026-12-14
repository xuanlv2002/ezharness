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

/* cuaCall 构造一次 request_compute_use 工具调用。 */
func cuaCall(id string) *types.ToolCall {
	return &types.ToolCall{ID: id, Name: CuaRequestToolName, Args: json.RawMessage(`{"app":"notepad.exe","purpose":"写笔记"}`)}
}

/*
runCuaCall 在 goroutine 里跑 OnToolStart，稍等等待者登记后再投递决策
（与 planconfirm_test 同语义：决策先于等待到达会被当过期丢弃）。
*/
func runCuaCall(t *testing.T, h *CuaConfirm, ch chan<- CuaDecision, call *types.ToolCall, d CuaDecision) (hook.Action, error) {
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

/* TestCuaConfirmApprove：同意后放行，工具随后落权限。 */
func TestCuaConfirmApprove(t *testing.T) {
	h, ch := NewCuaConfirm()
	call := cuaCall("c1")
	act, err := runCuaCall(t, h, ch, call, CuaDecision{CallID: "c1", Approve: true})
	if err != nil {
		t.Fatalf("OnToolStart: %v", err)
	}
	if act.Kind != hook.KindProceed {
		t.Fatalf("expect proceed, got %v", act.Kind)
	}
	if string(call.Args) != `{"app":"notepad.exe","purpose":"写笔记"}` {
		t.Fatalf("approve must not rewrite args, got %s", call.Args)
	}
}

/* TestCuaConfirmReject：拒绝短路调用，理由进工具结果。 */
func TestCuaConfirmReject(t *testing.T) {
	h, ch := NewCuaConfirm()
	call := cuaCall("c2")
	act, err := runCuaCall(t, h, ch, call, CuaDecision{CallID: "c2", Approve: false, Reason: "别动微信"})
	if err != nil {
		t.Fatalf("OnToolStart: %v", err)
	}
	if act.Kind != hook.KindSkip {
		t.Fatalf("expect skip, got %v", act.Kind)
	}
	if !strings.Contains(act.Result, "别动微信") || !strings.Contains(act.Result, "不要重复提交") {
		t.Fatalf("skip result = %q", act.Result)
	}
}

/* TestCuaConfirmIgnoresOtherCalls：其它工具一律放行。 */
func TestCuaConfirmIgnoresOtherCalls(t *testing.T) {
	h, _ := NewCuaConfirm()
	for _, c := range []*types.ToolCall{
		{ID: "c3", Name: "computer", Args: json.RawMessage(`{"action":"list_windows"}`)},
		{ID: "c4", Name: "terminal", Args: json.RawMessage(`{"command":"ls"}`)},
	} {
		act, err := h.OnToolStart(context.Background(), newTestState(nil), c)
		if err != nil || act.Kind != hook.KindProceed {
			t.Fatalf("%s/%s: act=%v err=%v", c.Name, c.ID, act, err)
		}
	}
}

/* TestCuaConfirmCtxCancel：用户停止轮次时等待立刻结束。 */
func TestCuaConfirmCtxCancel(t *testing.T) {
	h, _ := NewCuaConfirm()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	act, err := h.OnToolStart(ctx, newTestState(nil), cuaCall("c5"))
	if err == nil {
		t.Fatalf("expect ctx error")
	}
	if act.Kind != hook.KindSkip {
		t.Fatalf("expect skip on cancel, got %v", act.Kind)
	}
}
