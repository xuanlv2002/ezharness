package hooks

import (
	"context"

	"github.com/xuanlv2002/ezloop/types"
)

/*
	OwnerReleaser 是「通知桌面释放某会话占用的浏览器页面」的能力面

（service.BrowserService 实现；hooks 不能反向依赖 service，走接口解耦）。
*/
type OwnerReleaser interface {
	ReleaseOwner(ctx context.Context, owner string)
}

/*
ReleaseOwner 是轮结束的收尾 hook：AI 对页面的占用跨整轮保持，轮结束即释放。

桌面侧另有 linger 兜底（桥断开、会话异常退出时不会永久卡在"AI 操作中"），
这里让它在一轮正常结束时立刻释放，用户不用等 linger 到期。
*/
type ReleaseOwner struct {
	Browser OwnerReleaser
	Owner   func() string
}

func (h *ReleaseOwner) Name() string { return "release-owner" }

func (h *ReleaseOwner) OnEnd(ctx context.Context, _ *types.LoopState) error {
	if h.Browser == nil || h.Owner == nil {
		return nil
	}
	if owner := h.Owner(); owner != "" {
		h.Browser.ReleaseOwner(ctx, owner)
	}
	return nil
}

/* NewReleaseOwner 构造轮结束释放 hook（browser 为 nil 时是空操作）。 */
func NewReleaseOwner(browser OwnerReleaser, owner func() string) *ReleaseOwner {
	return &ReleaseOwner{Browser: browser, Owner: owner}
}
