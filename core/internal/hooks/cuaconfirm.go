/*
cuaconfirm 让「开启电脑操作权限」先经用户确认：模型调用 request_compute_use
时发 cua.request 事件并阻塞，用户在时间线确认卡里同意或拒绝。

与 planconfirm / askuser 同构：阻塞在 channel 上，中断/恢复对引擎透明。
同意 → Proceed，工具照常执行（把应用写进本会话白名单并打开会话总开关）；
拒绝 → Skip，理由作为工具结果交回模型。
*/
package hooks

import (
	"context"
	"strings"
	"sync"

	"github.com/xuanlv2002/ezloop/event"
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"
)

/* EventCuaRequest 是电脑操作授权请求事件（Data 为 *types.ToolCall，前端解析 Args）。 */
const EventCuaRequest = event.EventType("cua.request")

/* CuaRequestToolName 是申请工具名（tools 包引用它做工具注册，hooks 不反向依赖 tools）。 */
const CuaRequestToolName = "request_compute_use"

/* CuaDecision 是对一次电脑操作授权请求的回应。CallID 留空视为回应当前请求。 */
type CuaDecision struct {
	CallID  string
	Approve bool
	Reason  string // 拒绝时的理由（原样交回模型）
}

/* CuaConfirm 是电脑操作授权确认 hook。 */
type CuaConfirm struct {
	mu      sync.Mutex
	waiters map[string]chan CuaDecision
}

/*
NewCuaConfirm 创建 hook 并返回决策 channel 的发送端。
决策必须从其他 goroutine 发送（与 approve.New 同理），同步发送会死锁。
*/
func NewCuaConfirm() (*CuaConfirm, chan<- CuaDecision) {
	ch := make(chan CuaDecision)
	h := &CuaConfirm{waiters: map[string]chan CuaDecision{}}
	go h.route(ch)
	return h, ch
}

func (h *CuaConfirm) Name() string { return "cuaconfirm" }

/* OnToolStart 只拦 request_compute_use，其余调用原样放行。 */
func (h *CuaConfirm) OnToolStart(ctx context.Context, state *types.LoopState, call *types.ToolCall) (hook.Action, error) {
	if call.Name != CuaRequestToolName {
		return hook.Proceed, nil
	}
	state.EmitEvent(EventCuaRequest, call)
	d, ok := h.await(ctx, call.ID)
	if !ok {
		return hook.Skip(""), ctx.Err()
	}
	return applyCuaDecision(d), nil
}

/* applyCuaDecision 按用户处置放行（同意，工具随后落权限）或短路调用（拒绝）。 */
func applyCuaDecision(d CuaDecision) hook.Action {
	if d.Approve {
		return hook.Proceed
	}
	msg := "用户没有同意开启电脑操作权限"
	if r := strings.TrimSpace(d.Reason); r != "" {
		msg += "，理由：" + r
	}
	return hook.Skip(msg + "。不要重复提交同一申请；请向用户说明情况或改用其他办法完成任务。")
}

/* await 阻塞取本 call 的决策；ctx 取消返回 false。 */
func (h *CuaConfirm) await(ctx context.Context, callID string) (CuaDecision, bool) {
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
func (h *CuaConfirm) route(ch <-chan CuaDecision) {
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
