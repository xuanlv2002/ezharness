/* 共享终端功能：term_tab / term_action 工具 + guide-term（场景选型与读写纪律）。 */
package service

import (
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
	"ezharness/core/internal/tools"
)

func termFeatureTools(env featureEnv) []types.Tool {
	return tools.SharedTerm(env.a.Term)
}

func termFeatureGuides(env featureEnv) []hook.Hook {
	if env.a.Term == nil {
		return nil
	}
	return []hook.Hook{hooks.NewGuide("guide-term", tools.TermGuide())}
}
