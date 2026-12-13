/*
Package sessionctx 是会话身份装饰器：给每次工具调用的 ctx 标上"这是哪个会话
在调用"。

共享资源（终端、浏览器标签）是全局的，任何会话都能操作——没有身份就无法
回答"这个终端现在是不是别的会话在用"。

**键与展示名分开**：占用互斥与释放必须用**唯一的会话 ID**，不能用标题。
标题来自本代首条用户消息，两条不同会话很可能同名（都发"你好"、从同一话题
分出两个分支），拿标题当键会导致互斥失效（两个会话同时写同一个终端）和
释放错对象（A 轮结束把 B 正持有的资源放掉）。标题只用于给人看的拒绝信息。

占用与互斥的判断在 service 层，这里只负责把身份放进 ctx。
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

/* identity 是一次工具调用的会话身份：ID 唯一（判互斥），Name 人可读（报错用）。 */
type identity struct {
	ID   string
	Name string
}

/* WithIdentity 给 ctx 标上会话身份（装配经 Warp 做这件事；此处主要供测试与直接调用）。 */
func WithIdentity(ctx context.Context, id, name string) context.Context {
	return context.WithValue(ctx, ctxKey{}, identity{ID: id, Name: name})
}

/* ID 返回 ctx 里的会话唯一标识（没标则为空）。互斥与释放一律用它。 */
func ID(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(identity)
	return v.ID
}

/* Name 返回 ctx 里的会话展示名（没标则为空）。只用于给人看的提示。 */
func Name(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(identity)
	return v.Name
}

/* Label 返回展示名；没名字时回落 ID——拼「正由「X」操作」这类文案用。 */
func Label(ctx context.Context) string {
	v, _ := ctx.Value(ctxKey{}).(identity)
	if v.Name != "" {
		return v.Name
	}
	return v.ID
}

/* Warp 返回工具中间件：调用时把身份写进 ctx。 */
func Warp(idOf, nameOf func() string) warp.ToolHandler {
	return func(_ event.Emitter, inner types.Tool) types.Tool {
		return &labeled{inner: inner, idOf: idOf, nameOf: nameOf}
	}
}

type labeled struct {
	inner        types.Tool
	idOf, nameOf func() string
}

func (t *labeled) Name() string                { return t.inner.Name() }
func (t *labeled) Description() string         { return t.inner.Description() }
func (t *labeled) ArgsSchema() json.RawMessage { return t.inner.ArgsSchema() }

func (t *labeled) Invoke(ctx context.Context, args json.RawMessage) (string, error) {
	id := ""
	if t.idOf != nil {
		id = t.idOf()
	}
	name := ""
	if t.nameOf != nil {
		name = t.nameOf()
	}
	if id != "" || name != "" {
		ctx = WithIdentity(ctx, id, name)
	}
	return t.inner.Invoke(ctx, args)
}
