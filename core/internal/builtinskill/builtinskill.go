/*
Package builtinskill 汇总内建技能：核心元技能（配 MCP、调 OpenAPI、装技能、
建技能）随本包内嵌；各功能模块的内建技能住在各自包里（quickapp / callback /
media / cua / memory 的 Skills），由 EnabledSkills 按能力开关过滤——能力关闭
时其内建技能一并退出 guide-skills、load_skill 与状态面板。
*/
package builtinskill

import (
	"embed"
	"slices"
	"sync"

	"github.com/xuanlv2002/ezloop/ext/hook/skill"

	"ezharness/core/internal/callback"
	"ezharness/core/internal/capability"
	"ezharness/core/internal/cua"
	"ezharness/core/internal/media"
	"ezharness/core/internal/memory"
	"ezharness/core/internal/quickapp"
)

//go:embed skills
var embedded embed.FS

var coreList = sync.OnceValue(func() []skill.Skill {
	entries, err := embedded.ReadDir("skills")
	if err != nil {
		return nil
	}
	var out []skill.Skill
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, rerr := embedded.ReadFile("skills/" + e.Name() + "/" + skill.SkillFile)
		if rerr != nil {
			continue
		}
		out = append(out, skill.ParseSkill(e.Name(), data))
	}
	return out
})

/* AllSkills 返回全部内建技能（核心 + 各模块，不按能力过滤；技能页展示用）。 */
func AllSkills() []skill.Skill {
	out := slices.Clone(coreList())
	out = append(out, quickapp.Skills()...)
	out = append(out, callback.Skills()...)
	out = append(out, media.Skills()...)
	out = append(out, cua.Skills()...)
	out = append(out, memory.Skills()...)
	return out
}

/* EnabledSkills 返回当前开启能力对应的内建技能（能力关闭时其内建技能一并过滤）。 */
func EnabledSkills(disabledCaps []string) []skill.Skill {
	disabled := capability.DisabledSkillIDs(disabledCaps)
	var out []skill.Skill
	for _, s := range AllSkills() {
		if !slices.Contains(disabled, skill.DirOf(s.Path)) {
			out = append(out, s)
		}
	}
	return out
}

/* IsBuiltin 报告技能目录名是否属于内建技能。 */
func IsBuiltin(dir string) bool {
	for _, s := range AllSkills() {
		if skill.DirOf(s.Path) == dir {
			return true
		}
	}
	return false
}
