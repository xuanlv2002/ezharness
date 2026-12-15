package hooks

import (
	"slices"
	"strings"
	"testing"
)

/* 能力开关 diff：关闭能力产出移除告知（工具/技能/提示段），开启能力产出恢复告知。 */
func TestDiffCapabilities(t *testing.T) {
	all := []string{"apps", "callbacks", "media", "memory", "cua"}
	got := diffCapabilities(all, []string{"apps", "callbacks", "media", "cua"})
	if len(got) != 1 || !strings.Contains(got[0], "关闭能力 长期记忆") || !strings.Contains(got[0], "工具已移除：memory") ||
		!strings.Contains(got[0], "技能已关闭：memory") || !strings.Contains(got[0], "指南已停用：guide-memory") {
		t.Fatalf("disable = %v", got)
	}
	got = diffCapabilities([]string{"apps", "callbacks", "media", "cua"}, all)
	if len(got) != 1 || !strings.Contains(got[0], "开启能力 长期记忆") || !strings.Contains(got[0], "memory") || !strings.Contains(got[0], "指南恢复：guide-memory") {
		t.Fatalf("enable = %v", got)
	}
	got = diffCapabilities(all, []string{"apps", "callbacks", "cua"})
	joined := strings.Join(got, " | ")
	if !strings.Contains(joined, "关闭能力 多媒体") || !strings.Contains(joined, "技能已关闭：media") || !strings.Contains(joined, "指南已停用：guide-media") {
		t.Fatalf("media disable = %v", got)
	}
	if !slices.Equal(diffCapabilities(all, all), nil) {
		t.Fatal("no change must produce no items")
	}
	// 锁定基础能力不可切换：旧基线缺这些 id 也不应被当作变更报出
	if got := diffCapabilities([]string{"apps", "callbacks", "media", "memory", "cua"},
		[]string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}); len(got) != 0 {
		t.Fatalf("locked capabilities must not diff: %v", got)
	}
}
