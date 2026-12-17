/*
takeovergate 是「用户接管了终端/浏览器页面」之后的接管审批：AI 的写操作
不再直接返回「用户已接管」报错，而是发 takeover.request 事件弹一个独立的
接管审批框（与通用安全审批无关，类似 ask_user 的独立人机请求）：

  - 用户同意 → 清除用户接管（释放锁），本次调用继续执行，由本次会话拿到锁；
  - 用户拒绝 → 短路本次调用，把拒绝（及理由）作为工具结果交回模型。

只拦会被「用户已接管」拒绝的写操作：term_action send、browser_action 的
navigate/eval/upload、browser_tab 的 select/close。只读动作（read/screenshot/
console/network 等）照常放行，不弹框。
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

/* EventTakeoverRequest 是接管审批请求事件（Data 为 TakeoverRequestData）。 */
const EventTakeoverRequest = event.EventType("takeover.request")

/* 接管审批处置动作。 */
const (
	TakeoverActionAllow = "allow" // 同意接管：清掉用户接管，本次调用继续
	TakeoverActionDeny  = "deny"  // 拒绝
)

/* TakeoverDecision 是对一次接管审批的回应。CallID 留空视为回应当前请求。 */
type TakeoverDecision struct {
	CallID string
	Action string // allow | deny
	Reason string // 拒绝理由（原样交回模型）
}

/* TakeoverRequestData 是 takeover.request 事件载荷（ID/Name/Args 与 ToolStartData 同构，通知栏直接解析）。 */
type TakeoverRequestData struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Args   json.RawMessage `json:"args"`
	Kind   string          `json:"kind"`   // terminal | browser
	Target string          `json:"target"` // 展示名（终端名 / 浏览器标签名）
}

/*
TakeoverProbe 是资源侧的接管状态面（service 层实现，hooks 不反向依赖 service）。

Taken 报告目标是否被用户接管（返回展示名）；Claim 在用户同意后清除用户
接管，让本次调用能拿到锁。
*/
type TakeoverProbe interface {
	Taken(ctx context.Context, kind, id string) (taken bool, label string)
	Claim(ctx context.Context, kind, id string) error
}

/* TakeoverGate 是接管审批 hook（每个会话一个实例）。 */
type TakeoverGate struct {
	probe   TakeoverProbe
	mu      sync.Mutex
	waiters map[string]chan TakeoverDecision
}

/* NewTakeoverGate 创建 hook 并返回决策 channel 的发送端（决策必须从其他 goroutine 发送）。 */
func NewTakeoverGate(probe TakeoverProbe) (*TakeoverGate, chan<- TakeoverDecision) {
	ch := make(chan TakeoverDecision)
	h := &TakeoverGate{probe: probe, waiters: map[string]chan TakeoverDecision{}}
	go h.route(ch)
	return h, ch
}

func (h *TakeoverGate) Name() string { return "takeovergate" }

/* takeoverTarget 判定这次调用是否会撞上「用户已接管」：返回资源类型与 id。 */
func takeoverTarget(call *types.ToolCall) (kind, id string, ok bool) {
	switch call.Name {
	case "term_action":
		var a struct {
			Action string `json:"action"`
			TabID  string `json:"tabId"`
		}
		if json.Unmarshal(call.Args, &a) != nil {
			return "", "", false
		}
		if strings.TrimSpace(a.Action) == "send" && strings.TrimSpace(a.TabID) != "" {
			return "terminal", strings.TrimSpace(a.TabID), true
		}
	case "browser_action":
		var a struct {
			Action string `json:"action"`
			TabID  string `json:"tabId"`
		}
		if json.Unmarshal(call.Args, &a) != nil {
			return "", "", false
		}
		switch strings.TrimSpace(a.Action) {
		case "navigate", "eval", "upload":
			if t := strings.TrimSpace(a.TabID); t != "" {
				return "browser", t, true
			}
		}
	case "browser_tab":
		var a struct {
			Action string `json:"action"`
			TabID  string `json:"tabId"`
		}
		if json.Unmarshal(call.Args, &a) != nil {
			return "", "", false
		}
		switch strings.TrimSpace(a.Action) {
		case "select", "close":
			if t := strings.TrimSpace(a.TabID); t != "" {
				return "browser", t, true
			}
		}
	}
	return "", "", false
}

func takeoverKindLabel(kind string) string {
	if kind == "browser" {
		return "浏览器页面"
	}
	return "共享终端"
}

/* OnToolStart 是接管审批主体：目标被用户接管 → 弹接管审批框并等待决策。 */
func (h *TakeoverGate) OnToolStart(ctx context.Context, state *types.LoopState, call *types.ToolCall) (hook.Action, error) {
	if h == nil || h.probe == nil {
		return hook.Proceed, nil
	}
	kind, id, ok := takeoverTarget(call)
	if !ok {
		return hook.Proceed, nil
	}
	taken, label := h.probe.Taken(ctx, kind, id)
	if !taken {
		return hook.Proceed, nil
	}
	if label == "" {
		label = id
	}
	state.EmitEvent(EventTakeoverRequest, TakeoverRequestData{
		ID: call.ID, Name: call.Name, Args: call.Args, Kind: kind, Target: label,
	})
	d, waitOK := h.await(ctx, call.ID)
	if !waitOK {
		return hook.Skip(""), ctx.Err()
	}
	if d.Action == TakeoverActionAllow {
		if err := h.probe.Claim(ctx, kind, id); err != nil {
			return hook.Skip("用户已同意接管" + takeoverKindLabel(kind) + "（" + label + "），但释放用户锁失败：" + err.Error() + "。请告知用户。"), nil
		}
		return hook.Proceed, nil
	}
	msg := "用户拒绝了你接管" + takeoverKindLabel(kind) + "（" + label + "）的请求"
	if r := strings.TrimSpace(d.Reason); r != "" {
		msg += "，理由：" + r
	}
	return hook.Skip(msg + "。请向用户说明情况并等待，不要绕过拦截反复请求接管。"), nil
}

/* await 阻塞取本 call 的决策；ctx 取消返回 false。 */
func (h *TakeoverGate) await(ctx context.Context, callID string) (TakeoverDecision, bool) {
	ch := make(chan TakeoverDecision, 1)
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
		return TakeoverDecision{}, false
	}
}

/* route 把共享 channel 上收到的决策按 CallID 投给对应等待者。 */
func (h *TakeoverGate) route(ch <-chan TakeoverDecision) {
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
