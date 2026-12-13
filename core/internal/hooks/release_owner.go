package hooks

import (
	"context"

	"github.com/xuanlv2002/ezloop/types"
)

/*
PageReleaser 是「轮结束时释放本会话占用的共享资源」的能力面。终端与浏览器
各实现一个（hooks 不能反向依赖 service，走接口解耦）。
*/
type PageReleaser interface {
	ReleaseOwner(ctx context.Context, owner string)
}

/*
ReleaseOwner 是轮结束的收尾 hook：本会话这一轮锁定的终端与浏览器页面全部释放。

占用只在"一轮进行中"有意义——这一轮做完了，会话就不再操作这些资源，继续
锁着只会让别人（用户、别的会话）莫名其妙地被拒。释放后资源回到无主状态：
用户交还也好、轮结束也好，之后都是**谁先调用谁锁定**，不记旧账。
*/
type ReleaseOwner struct {
	Term    PageReleaser
	Browser PageReleaser
	Owner   func() string
}

func (h *ReleaseOwner) Name() string { return "release-owner" }

func (h *ReleaseOwner) OnEnd(ctx context.Context, _ *types.LoopState) error {
	if h.Owner == nil {
		return nil
	}
	owner := h.Owner()
	if owner == "" {
		return nil
	}
	/* ctx 可能已随轮结束被取消：释放要送到，用独立超时的上下文 */
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	if h.Term != nil {
		h.Term.ReleaseOwner(ctx, owner)
	}
	if h.Browser != nil {
		h.Browser.ReleaseOwner(ctx, owner)
	}
	return nil
}

/* releaseTimeout 是轮结束释放的等待上限：通知不到也无妨（资源侧另有兜底）。 */
const releaseTimeout = 3e9 // 3s

/* NewReleaseOwner 构造轮结束释放 hook（任一 releaser 为 nil 即跳过该项）。 */
func NewReleaseOwner(term, browser PageReleaser, owner func() string) *ReleaseOwner {
	return &ReleaseOwner{Term: term, Browser: browser, Owner: owner}
}
