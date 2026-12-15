package hooks

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/types"
)

/* sectionByTag 按标签取变更段（找不到返回 nil）。 */
func sectionByTag(sections []ResChangeSection, tag string) *ResChangeSection {
	for i := range sections {
		if sections[i].Tag == tag {
			return &sections[i]
		}
	}
	return nil
}

func hasLine(sec *ResChangeSection, sub string) bool {
	if sec == nil {
		return false
	}
	for _, l := range sec.Lines {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

/* 能力开关 diff：关闭/开启能力产出完整告知（工具、技能、指南各写明恢复/关闭）。 */
func TestDiffCapabilities(t *testing.T) {
	all := []string{"apps", "callbacks", "media", "memory", "cua"}
	got := diffCapabilities(all, []string{"apps", "callbacks", "media", "cua"})
	if len(got) != 1 || !strings.Contains(got[0], "关闭能力 长期记忆") ||
		!strings.Contains(got[0], "工具 memory 已移除") ||
		!strings.Contains(got[0], "技能 memory 已关闭") ||
		!strings.Contains(got[0], "指南 guide-memory 已停用") {
		t.Fatalf("disable = %v", got)
	}
	got = diffCapabilities([]string{"apps", "callbacks", "media", "cua"}, all)
	if len(got) != 1 || !strings.Contains(got[0], "开启能力 长期记忆") ||
		!strings.Contains(got[0], "工具 memory 已恢复") ||
		!strings.Contains(got[0], "技能 memory 已恢复") ||
		!strings.Contains(got[0], "指南 guide-memory 已恢复") {
		t.Fatalf("enable = %v", got)
	}
	if len(diffCapabilities(all, all)) != 0 {
		t.Fatal("no change must produce no items")
	}
	// 锁定基础能力不可切换：旧基线缺这些 id 也不应被当作变更报出
	if g := diffCapabilities([]string{"apps", "callbacks", "media", "memory", "cua"},
		[]string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}); len(g) != 0 {
		t.Fatalf("locked capabilities must not diff: %v", g)
	}
}

/*
能力关闭 / 重新开启都如实记录到各自标签：能力、工具、技能、记忆各段都写，
不做基线冻结。
*/
func TestCapabilityToggleHonestReport(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	b, _ := json.Marshal([]MemoryItem{{ID: "u1", Text: "旧记忆"}})
	if err := fsys.Write(ctx, UserJson, b); err != nil {
		t.Fatal(err)
	}
	store := NewStore(fsys, "t-cap")
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, nil, nil, nil, nil)
	caps := []string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}
	tools := []string{"read_file", "memory", "read_file"}
	h.SetCapabilities(func() []string { return caps })
	h.SetToolList(func() []string { return tools })
	run := func() []ResChangeSection {
		state := newTestState([]types.Message{{Role: types.RoleUser, Content: "q"}})
		if err := h.OnStart(ctx, state); err != nil {
			t.Fatal(err)
		}
		var out []ResChangeSection
		for _, m := range state.Messages {
			if !strings.Contains(m.Content, "<"+ResChangeTag+">") {
				continue
			}
			// 从消息里还原标签段验证渲染与事件同源
			idx := strings.Index(m.Content, "<"+ResChangeTag+">")
			inner := m.Content[idx:]
			for _, part := range strings.Split(inner, "<") {
				if !strings.Contains(part, ">") {
					continue
				}
				tag := part[:strings.Index(part, ">")]
				if !strings.HasSuffix(tag, "_change") || tag == ResChangeTag {
					continue
				}
				body := part[strings.Index(part, ">")+1:]
				if j := strings.Index(body, "</"+tag+">"); j >= 0 {
					body = body[:j]
				}
				var lines []string
				for _, l := range strings.Split(strings.TrimSpace(body), "\n") {
					if l != "" {
						lines = append(lines, l)
					}
				}
				out = append(out, ResChangeSection{Tag: tag, Lines: lines})
			}
		}
		return out
	}
	run() // 首轮建基线

	// 关闭长期记忆：能力、工具、技能、记忆各段都如实报告
	caps = []string{"apps", "callbacks", "media", "cua", "skills", "mcp", "openapi"}
	tools = []string{"read_file"}
	secs := run()
	if !hasLine(sectionByTag(secs, TagCapabilityChange), "关闭能力 长期记忆") {
		t.Fatalf("capability section wrong: %+v", secs)
	}
	if !hasLine(sectionByTag(secs, TagToolChange), "关闭工具 memory") {
		t.Fatalf("tool section wrong: %+v", secs)
	}
	if !hasLine(sectionByTag(secs, TagSkillChange), "停用技能 memory") {
		t.Fatalf("skill section wrong: %+v", secs)
	}
	if !hasLine(sectionByTag(secs, TagMemoryChange), "移除记忆 user u1") {
		t.Fatalf("memory section wrong: %+v", secs)
	}

	// 重新开启：能力、工具、技能（带描述）、记忆都如实报告恢复
	caps = []string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}
	tools = []string{"read_file", "memory"}
	secs = run()
	if !hasLine(sectionByTag(secs, TagCapabilityChange), "开启能力 长期记忆") {
		t.Fatalf("capability enable section wrong: %+v", secs)
	}
	if !hasLine(sectionByTag(secs, TagToolChange), "开启工具 memory") {
		t.Fatalf("tool enable section wrong: %+v", secs)
	}
	if l := sectionByTag(secs, TagSkillChange); !hasLine(l, "启用技能 memory：") {
		t.Fatalf("skill enable should carry description: %+v", l)
	}
	if !hasLine(sectionByTag(secs, TagMemoryChange), "新增记忆 user u1：旧记忆") {
		t.Fatalf("memory restore section wrong: %+v", secs)
	}
}
