package service

import (
	"context"
	"strings"
	"testing"

	"ezharness/core/internal/capability"
	"ezharness/core/internal/domain"
)

/* 内建功能技能与所属能力绑定：能力关闭时技能在技能页标 capabilityOff 且不可单独启停。 */
func TestSkillBindingToCapability(t *testing.T) {
	t.Chdir(t.TempDir())
	hub := domain.NewHub()
	st := domain.DefaultSettings()
	st.DisabledCapabilities = []string{capability.Apps}
	hub.ApplySettings(st)
	m := &MemoryService{Hub: hub}

	cfg := m.Config(context.Background())
	find := func(id string) SkillEntryView {
		for _, it := range cfg.Skills.Items {
			if it.ID == id {
				return it
			}
		}
		t.Fatalf("技能页缺条目 %s", id)
		return SkillEntryView{}
	}
	qa := find("quick-app")
	if !qa.Builtin || qa.Capability != capability.Apps || qa.CapabilityName == "" || !qa.CapabilityOff || qa.Enabled {
		t.Fatalf("quick-app 应随能力 apps 关闭: %+v", qa)
	}
	// 核心技能不属于任何能力，不受影响
	oa := find("open-api")
	if oa.Capability != "" || oa.CapabilityOff || !oa.Enabled {
		t.Fatalf("open-api 不应绑定能力: %+v", oa)
	}
	// 能力关闭时单独启停被拒
	err := m.ToggleSkill(context.Background(), "quick-app", true)
	if err == nil || !strings.Contains(err.Error(), "能力") {
		t.Fatalf("关闭能力下启停技能应被拒: %v", err)
	}
	// 重新开启能力后恢复可启停
	st.DisabledCapabilities = nil
	hub.ApplySettings(st)
	if err := m.ToggleSkill(context.Background(), "quick-app", false); err != nil {
		t.Fatalf("能力开启后应可禁用技能: %v", err)
	}
	if got := findAfter(context.Background(), m, "quick-app"); got.Enabled || got.CapabilityOff {
		t.Fatalf("禁用后状态不对: %+v", got)
	}
}

/* findAfter 重新拉一次技能页配置并取指定技能。 */
func findAfter(ctx context.Context, m *MemoryService, id string) SkillEntryView {
	for _, it := range m.Config(ctx).Skills.Items {
		if it.ID == id {
			return it
		}
	}
	return SkillEntryView{}
}
