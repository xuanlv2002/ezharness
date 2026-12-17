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

/* fakeTakeoverProbe 模拟一个被用户接管的资源：Taken 恒 true，Claim 清掉接管。 */
type fakeTakeoverProbe struct {
	taken  map[string]bool
	claims []string
}

func (f *fakeTakeoverProbe) Taken(_ context.Context, kind, id string) (bool, string) {
	if f.taken[kind+":"+id] {
		return true, "名字 [" + id + "]"
	}
	return false, ""
}

func (f *fakeTakeoverProbe) Claim(_ context.Context, kind, id string) error {
	f.claims = append(f.claims, kind+":"+id)
	f.taken[kind+":"+id] = false
	return nil
}

func runTakeoverCall(t *testing.T, h *TakeoverGate, ch chan<- TakeoverDecision, call *types.ToolCall, d TakeoverDecision) (hook.Action, error) {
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

/* TestTakeoverGateAllow：用户同意接管 → 清用户锁（Claim），调用继续。 */
func TestTakeoverGateAllow(t *testing.T) {
	probe := &fakeTakeoverProbe{taken: map[string]bool{"terminal:t1": true}}
	h, ch := NewTakeoverGate(probe)
	call := &types.ToolCall{ID: "c1", Name: "term_action", Args: json.RawMessage(`{"action":"send","tabId":"t1","command":"ls"}`)}
	act, err := runTakeoverCall(t, h, ch, call, TakeoverDecision{CallID: "c1", Action: TakeoverActionAllow})
	if err != nil || act.Kind != hook.KindProceed {
		t.Fatalf("act=%v err=%v", act, err)
	}
	if len(probe.claims) != 1 || probe.claims[0] != "terminal:t1" {
		t.Fatalf("claims=%v", probe.claims)
	}
}

/* TestTakeoverGateDeny：用户拒绝 → 短路并带理由交回模型，不释放锁。 */
func TestTakeoverGateDeny(t *testing.T) {
	probe := &fakeTakeoverProbe{taken: map[string]bool{"browser:b2": true}}
	h, ch := NewTakeoverGate(probe)
	call := &types.ToolCall{ID: "c2", Name: "browser_action", Args: json.RawMessage(`{"action":"eval","tabId":"b2","js":"1"}`)}
	act, err := runTakeoverCall(t, h, ch, call, TakeoverDecision{CallID: "c2", Action: TakeoverActionDeny, Reason: "我先看完"})
	if err != nil || act.Kind != hook.KindSkip {
		t.Fatalf("act=%v err=%v", act, err)
	}
	if !strings.Contains(act.Result, "我先看完") || !strings.Contains(act.Result, "拒绝") {
		t.Fatalf("result=%q", act.Result)
	}
	if len(probe.claims) != 0 {
		t.Fatalf("deny must not claim: %v", probe.claims)
	}
}

/* TestTakeoverGateSkipsNonTakenAndReadOnly：未被用户接管、或只读/非相关调用直接放行不弹框。 */
func TestTakeoverGateSkipsNonTakenAndReadOnly(t *testing.T) {
	probe := &fakeTakeoverProbe{taken: map[string]bool{"terminal:t1": true}}
	h, _ := NewTakeoverGate(probe)
	for _, call := range []*types.ToolCall{
		{ID: "c3", Name: "term_action", Args: json.RawMessage(`{"action":"read","tabId":"t1"}`)},
		{ID: "c4", Name: "browser_action", Args: json.RawMessage(`{"action":"read","tabId":"b2"}`)},
		{ID: "c5", Name: "browser_action", Args: json.RawMessage(`{"action":"navigate","tabId":"b9","url":"x"}`)},
		{ID: "c6", Name: "terminal", Args: json.RawMessage(`{"command":"ls"}`)},
	} {
		act, err := h.OnToolStart(context.Background(), newTestState(nil), call)
		if err != nil || act.Kind != hook.KindProceed {
			t.Fatalf("%s: act=%v err=%v", call.Name, act, err)
		}
	}
}

/* TestTakeoverGateCtxCancel：轮取消时等待立刻结束。 */
func TestTakeoverGateCtxCancel(t *testing.T) {
	probe := &fakeTakeoverProbe{taken: map[string]bool{"terminal:t1": true}}
	h, _ := NewTakeoverGate(probe)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	act, err := h.OnToolStart(ctx, newTestState(nil), &types.ToolCall{ID: "c7", Name: "term_action", Args: json.RawMessage(`{"action":"send","tabId":"t1"}`)})
	if err == nil || act.Kind != hook.KindSkip {
		t.Fatalf("act=%v err=%v", act, err)
	}
}
