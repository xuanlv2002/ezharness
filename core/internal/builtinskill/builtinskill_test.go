package builtinskill

import (
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/ext/hook/skill"

	"ezharness/core/internal/capability"
)

// 内嵌技能可解析：name/description/instructions 齐全，块标量指示符不泄漏。
func TestSkillsEmbedded(t *testing.T) {
	skills := EnabledSkills(nil)
	if len(skills) < 2 {
		t.Fatalf("builtin skills: %+v", skills)
	}
	for _, s := range skills {
		if s.Name == "" || s.Description == "" || s.Instructions == "" || s.Path == "" {
			t.Fatalf("incomplete skill: %+v", s)
		}
		if strings.ContainsAny(s.Description[:1], "|>") {
			t.Fatalf("block scalar indicator leaked: %q", s.Description)
		}
		if !IsBuiltin(strings.TrimSuffix(s.Path, "/SKILL.md")) {
			t.Fatalf("IsBuiltin must accept %q", s.Path)
		}
	}
	if IsBuiltin("no-such-skill") {
		t.Fatal("IsBuiltin must reject unknown dir")
	}
	// 钉住技能名：embed 资源被误删/误 ignore 时立刻暴露
	if !HasSkill(skills, "quick-app") || !HasSkill(skills, "callback") || !HasSkill(skills, "media") {
		t.Fatal("missing builtin skill: quick-app / callback / media")
	}
}

/* 能力关闭时其内建技能退出清单，核心技能恒在。 */
func TestEnabledSkillsFollowCapability(t *testing.T) {
	off := capability.DisabledSkillIDs([]string{capability.Apps, capability.Media})
	for _, s := range EnabledSkills([]string{capability.Apps, capability.Media}) {
		if s.Name == "quick-app" || s.Name == "media" {
			t.Fatalf("disabled capability skill leaked: %s", s.Name)
		}
	}
	if len(off) != 2 {
		t.Fatalf("disabled skills = %v", off)
	}
	if !HasSkill(EnabledSkills([]string{capability.Apps}), "callback") {
		t.Fatal("callback skill must stay when only apps disabled")
	}
}

/* HasSkill 判断技能清单里是否有名为 name 的技能。 */
func HasSkill(list []skill.Skill, name string) bool {
	for _, s := range list {
		if s.Name == name {
			return true
		}
	}
	return false
}
