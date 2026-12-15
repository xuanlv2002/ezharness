/* 技能功能：guide-skills（技能清单 + load_skill 用法；工具由 ezloop skilltool hook 提供）。 */
package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xuanlv2002/ezloop/ext/hook/skill"
	"github.com/xuanlv2002/ezloop/hook"

	"ezharness/core/internal/builtinskill"
	"ezharness/core/internal/domain"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
)

func skillsFeatureGuides(env featureEnv) []hook.Hook {
	fsys := env.s.Fsys
	a := env.a
	return []hook.Hook{hooks.NewFuncGuide("guide-skills", func() string {
		return skillsGuide(context.Background(), fsys, a.Hub.SettingsSnapshot())
	})}
}

/*
skillsGuide 技能清单段：清单 + 使用入口（load_skill）+ 维护入口
（SKILL.md 可编辑）+ 停用名单。发现纪律（以此为准、不读目录）唯一归属。
*/
func skillsGuide(ctx context.Context, fsys osfs.OS, st domain.Settings) string {
	skills := builtinskill.EnabledSkills(st.DisabledCapabilities)
	if user, err := skill.LoadDir(ctx, fsys, hooks.SkillsDir); err == nil {
		// 与内建同名的用户技能让位（内建优先），清单与技能页同一归置
		for _, sk := range user {
			if !slices.ContainsFunc(skills, func(b skill.Skill) bool { return skill.DirOf(b.Path) == skill.DirOf(sk.Path) }) {
				skills = append(skills, sk)
			}
		}
	}
	memRoot := ""
	if dataDir, err := os.Getwd(); err == nil {
		memRoot = filepath.ToSlash(filepath.Join(dataDir, "memory"))
	}
	var b strings.Builder
	b.WriteString("<tool-guide>\n# 技能 load_skill\n")
	b.WriteString("（技能清单，以此为准，不要读取 skills 目录来发现；使用前先 load_skill 获取完整指令与脚本路径。" +
		"正文在 " + memRoot + "/skills/<名>/SKILL.md，可用文件工具编辑，改动下个 session 生效；" +
		"轮内变更（新增/移除/启用/停用）见 <resource_change>。标注〔内建〕的技能随应用分发，正文同样可 load_skill 查看。" +
		"停用项只列名不可用，load_skill 会拒绝，不要尝试；用户需要时会在技能页启用）")
	if len(skills) == 0 {
		b.WriteString("\n（暂无技能）")
	}
	var offNames []string
	for _, sk := range skills {
		if slices.Contains(st.DisabledSkills, skill.DirOf(sk.Path)) {
			offNames = append(offNames, sk.Name)
			continue
		}
		desc := sk.Description
		if desc == "" {
			desc = "（无描述）"
		}
		mark := ""
		if builtinskill.IsBuiltin(skill.DirOf(sk.Path)) {
			mark = "〔内建〕"
		}
		fmt.Fprintf(&b, "\n- %s%s: %s", sk.Name, mark, desc)
	}
	// 停用的只列名字并标「已停用」（存在但不可用）——有/没有与启用/停用是两件事
	slices.Sort(offNames)
	for _, n := range offNames {
		b.WriteString("\n- " + n + "（已停用）")
	}
	b.WriteString("\n</tool-guide>")
	return b.String()
}
