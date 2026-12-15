/* 电脑操作（computer use）模块的内建技能：computer-use，随应用分发，不落用户技能目录。 */
package cua

import (
	"embed"
	"sync"

	"github.com/xuanlv2002/ezloop/ext/hook/skill"
)

//go:embed skills
var skillFS embed.FS

var skillList = sync.OnceValue(func() []skill.Skill {
	entries, err := skillFS.ReadDir("skills")
	if err != nil {
		return nil
	}
	var out []skill.Skill
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, rerr := skillFS.ReadFile("skills/" + e.Name() + "/" + skill.SkillFile)
		if rerr != nil {
			continue
		}
		out = append(out, skill.ParseSkill(e.Name(), data))
	}
	return out
})

/* Skills 返回电脑操作模块的内建技能。 */
func Skills() []skill.Skill { return skillList() }
