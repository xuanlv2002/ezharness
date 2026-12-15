/*
features 把每个功能收成一个装配单元：功能元数据（capability.Def）+ 自己的
工具 + 自己的指南（+ 额外 hook）。Assemble 按 featureList 逐项装配，能力
关闭时整项跳过——新增功能只需加一个 feature 文件并在 featureList 注册。
*/
package service

import (
	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/capability"
	"ezharness/core/internal/domain"
)

/* featureEnv 是功能装配时能拿到的上下文（服务与当前会话）。 */
type featureEnv struct {
	a       *AgentService
	s       *domain.Session
	cuaGate hook.Hook
}

/* feature 是一个功能：tools 与 guides/hooks 各自按 env 现造。 */
type feature struct {
	id     string
	tools  func(env featureEnv) []types.Tool
	guides func(env featureEnv) []hook.Hook
	hooks  func(env featureEnv) []hook.Hook
}

/* featureList 全部功能（顺序即装配顺序）；锁定功能恒开启。 */
func featureList() []feature {
	return []feature{
		{id: capability.Apps, tools: appsFeatureTools, guides: appsFeatureGuides},
		{id: capability.Callbacks, tools: callbacksFeatureTools, guides: callbacksFeatureGuides},
		{id: capability.Media, tools: mediaFeatureTools, guides: mediaFeatureGuides},
		{id: capability.Memory, tools: memoryFeatureTools, guides: memoryFeatureGuides},
		{id: capability.Cua, tools: cuaFeatureTools, guides: cuaFeatureGuides, hooks: cuaFeatureHooks},
		{id: capability.Term, tools: termFeatureTools, guides: termFeatureGuides},
		{id: capability.Browser, tools: browserFeatureTools, guides: browserFeatureGuides},
		{id: capability.OpenAPI, tools: openapiFeatureTools, guides: openapiFeatureGuides},
		{id: capability.Skills, guides: skillsFeatureGuides},
		{id: capability.Mcp, guides: mcpFeatureGuides},
	}
}

/* featureEnabled 判断功能在当前设置下是否装配（锁定功能不受开关影响）。 */
func featureEnabled(st domain.Settings, id string) bool {
	return capability.IsEnabled(st.DisabledCapabilities, id)
}
