/* 电脑操作（compute use）功能：computer 工具 + guide-cua + 权限闸 hook。 */
package service

import (
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
	"ezharness/core/internal/tools"
)

func cuaFeatureTools(env featureEnv) []types.Tool {
	if env.a.Cua == nil {
		return nil
	}
	return tools.Computer(env.a.Cua)
}

func cuaFeatureGuides(env featureEnv) []hook.Hook {
	if env.a.Cua == nil {
		return nil
	}
	return []hook.Hook{hooks.NewGuide("guide-cua", tools.CuaGuide())}
}

/* cuaFeatureHooks 权限闸：需审批的 computer 调用弹确认卡并阻塞，同意后记入本会话授权。 */
func cuaFeatureHooks(env featureEnv) []hook.Hook {
	if env.cuaGate == nil {
		return nil
	}
	return []hook.Hook{env.cuaGate}
}
