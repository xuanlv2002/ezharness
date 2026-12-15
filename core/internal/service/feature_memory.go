/* 长期记忆功能：memory 工具 + guide-memory（读写纪律与当前条目/项目清单）。 */
package service

import (
	"context"
	"strings"

	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/tools"
)

func memoryFeatureTools(env featureEnv) []types.Tool {
	return []types.Tool{tools.Memory(env.s.Fsys)}
}

func memoryFeatureGuides(env featureEnv) []hook.Hook {
	fsys := env.s.Fsys
	return []hook.Hook{hooks.NewFuncGuide("guide-memory", func() string {
		return memoryGuide(context.Background(), fsys)
	})}
}

/* memoryGuide 长期记忆功能指南：条目/项目清单 + 读写纪律。 */
func memoryGuide(ctx context.Context, fsys osfs.OS) string {
	userItems, _ := hooks.LoadItems(ctx, fsys, hooks.UserJson)
	soulItems, _ := hooks.LoadItems(ctx, fsys, hooks.SoulJson)
	projects, _ := hooks.LoadProjects(ctx, fsys)
	var projLines strings.Builder
	if len(projects) == 0 {
		projLines.WriteString("（暂无）")
	} else {
		for _, pr := range projects {
			projLines.WriteString("- " + pr.ID + " — " + pr.Name + " — " + pr.Description + "\n")
		}
	}
	return "<tool-guide>\n" +
		"# 长期记忆 memory\n" +
		"- 读写纪律（优先级最高）：记忆只能用 memory 工具读写（不可用文件工具读写 memory/）；提交先存待确认区，用户确认后才生效，生效与否看下一轮 <resource_change>；宁精勿杂。\n" +
		"- 什么时候写、怎么写、待确认流程与排错：load_skill memory。\n" +
		"# user（用户个人信息）\n" + renderMemoryItems(userItems) +
		"\n# soul（你的灵魂：用户对你的期望）\n" + renderMemoryItems(soulItems) +
		"\n# project（项目索引：id — 名称 — 描述）\n" + strings.TrimSuffix(projLines.String(), "\n") +
		"\n</tool-guide>"
}
