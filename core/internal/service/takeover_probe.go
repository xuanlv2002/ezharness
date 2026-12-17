package service

import (
	"context"

	"ezharness/core/internal/hooks"
)

/*
takeoverProbe 把终端/浏览器服务的「用户接管」状态面接给 hooks.TakeoverGate：

  - terminal：TerminalService.UserTaken / ReleaseTerm
  - browser：BrowserService.TabTakenByUser / ReleaseUserTab

用户同意接管请求后 Claim 清掉用户接管（释放锁），本次调用继续执行。
*/
type takeoverProbe struct {
	term    *TerminalService
	browser *BrowserService
}

func (p *takeoverProbe) Taken(ctx context.Context, kind, id string) (bool, string) {
	if kind == "terminal" {
		if p.term == nil {
			return false, ""
		}
		return p.term.UserTaken(id)
	}
	if kind == "browser" {
		if p.browser == nil {
			return false, ""
		}
		return p.browser.TabTakenByUser(ctx, id)
	}
	return false, ""
}

func (p *takeoverProbe) Claim(ctx context.Context, kind, id string) error {
	if kind == "terminal" {
		if p.term == nil {
			return nil
		}
		return p.term.ReleaseTerm(id)
	}
	if kind == "browser" {
		if p.browser == nil {
			return nil
		}
		return p.browser.ReleaseUserTab(ctx, id)
	}
	return nil
}

var _ hooks.TakeoverProbe = (*takeoverProbe)(nil)
