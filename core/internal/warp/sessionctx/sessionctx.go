/*
Package sessionctx 是会话身份装饰器：给每次工具调用的 ctx 标上"这是哪个会话
在调用"。

共享资源（终端、浏览器标签）是全局的，任何会话都能操作——没有身份就无法
回答"这个终端现在是不是别的会话在用"。占用与互斥的判断在 service 层，这里
只负责把身份放进 ctx。会话标识取会话标题（为空回落 id），模型拿到的拒绝
信息才是人能看懂的（「正由 会话xxx 操作」而不是一串 id）。
*/
package sessionctx

import (
	"context"
	"encoding/json"

	"github.com/xuanlv2002/ezloop/event"
	"github.com/xuanlv2002/ezloop/types"
	"github.com/xuanlv2002/ezloop/warp"
)

type ctxKey struct{}

/* WithLabel 给 ctx 标上会话标识（装配经 Warp 做这件事；此处主要供测试与直接调用）。 */
func WithLabel(ctx context.Context, label string) context.Context {
	return context.WithValue(ctx, ctxKey{}, label)
}

/* Label 返回 ctx 里的会话标识（没标则为空）。 */
func Label(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(string)
	return v
}

/* Warp 返回工具中间件：调用时把 owner 写进 ctx。 */
func Warp(owner func() string) warp.ToolHandler {
	return func(_ event.Emitter, inner types.Tool) types.Tool {
		return &labeled{inner: inner, owner: owner}
	}
}

type labeled struct {
	inner types.Tool
	owner func() string
}

func (t *labeled) Name() string                { return t.inner.Name() }
func (t *labeled) Description() string         { return t.inner.Description() }
func (t *labeled) ArgsSchema() json.RawMessage { return t.inner.ArgsSchema() }

func (t *labeled) Invoke(ctx context.Context, args json.RawMessage) (string, error) {
	if o := t.owner(); o != "" {
		ctx = context.WithValue(ctx, ctxKey{}, o)
	}
	return t.inner.Invoke(ctx, args)
}
