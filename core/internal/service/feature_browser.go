/* 共享浏览器功能：browser_tab / browser_action 工具 + guide-browser（场景选型与核样式纪律）。 */
package service

import (
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
	"ezharness/core/internal/tools"
)

func browserFeatureTools(env featureEnv) []types.Tool {
	return tools.SharedBrowser(env.a.Browser)
}

func browserFeatureGuides(env featureEnv) []hook.Hook {
	if env.a.Browser == nil {
		return nil
	}
	return []hook.Hook{hooks.NewGuide("guide-browser", tools.BrowserGuide())}
}
