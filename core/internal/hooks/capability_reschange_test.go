package hooks

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/types"
)

/* 能力开关 diff：关闭/开启能力产出简明条目（工具/技能/指南 一并列名），并返回本轮切换的能力集合。 */
func TestDiffCapabilities(t *testing.T) {
	all := []string{"apps", "callbacks", "media", "memory", "cua"}
	got, toggled := diffCapabilities(all, []string{"apps", "callbacks", "media", "cua"})
	if len(got) != 1 || got[0] != "关闭能力 长期记忆（移除 memory、guide-memory）" || !toggled["memory"] {
		t.Fatalf("disable = %v toggled=%v", got, toggled)
	}
	got, toggled = diffCapabilities([]string{"apps", "callbacks", "media", "cua"}, all)
	if len(got) != 1 || got[0] != "开启能力 长期记忆（恢复 memory、guide-memory）" || !toggled["memory"] {
		t.Fatalf("enable = %v toggled=%v", got, toggled)
	}
	got, _ = diffCapabilities(all, []string{"apps", "callbacks", "cua"})
	joined := strings.Join(got, " | ")
	if !strings.Contains(joined, "关闭能力 多媒体") || !strings.Contains(joined, "media") || !strings.Contains(joined, "guide-media") {
		t.Fatalf("media disable = %v", got)
	}
	if g, tg := diffCapabilities(all, all); !slices.Equal(g, nil) || len(tg) != 0 {
		t.Fatal("no change must produce no items")
	}
	// 锁定基础能力不可切换：旧基线缺这些 id 也不应被当作变更报出
	if g, tg := diffCapabilities([]string{"apps", "callbacks", "media", "memory", "cua"},
		[]string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}); len(g) != 0 || len(tg) != 0 {
		t.Fatalf("locked capabilities must not diff: %v %v", g, tg)
	}
}

/*
能力关闭再开启不得把辖下既有资源误报成新增：关闭期间基线冻结，开启那一轮
只报能力本身，之后恢复正常 diff。
*/
func TestCapabilityToggleFreezesScopedBaseline(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	writeMem := func(items []MemoryItem) {
		b, _ := json.Marshal(items)
		if err := fsys.Write(ctx, UserJson, b); err != nil {
			t.Fatal(err)
		}
	}
	writeMem([]MemoryItem{{ID: "u1", Text: "旧记忆"}})
	store := NewStore(fsys, "t-cap")
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, nil, nil, nil, nil)
	caps := []string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}
	h.SetCapabilities(func() []string { return caps })
	run := func() string {
		state := newTestState([]types.Message{{Role: types.RoleUser, Content: "q"}})
		if err := h.OnStart(ctx, state); err != nil {
			t.Fatal(err)
		}
		for _, m := range state.Messages {
			if strings.Contains(m.Content, "<"+ResChangeTag+">") {
				return m.Content
			}
		}
		return ""
	}
	run() // 首轮建基线（u1）

	// 关闭长期记忆：只报能力关闭，不报记忆移除
	caps = []string{"apps", "callbacks", "media", "cua"}
	msg := run()
	if !strings.Contains(msg, "关闭能力 长期记忆") || strings.Contains(msg, "移除记忆") {
		t.Fatalf("disable round wrong: %q", msg)
	}

	// 关闭期间新增记忆、再跑一轮：零变更（基线冻结）
	writeMem([]MemoryItem{{ID: "u1", Text: "旧记忆"}, {ID: "u2", Text: "关闭期间新增"}})
	if msg := run(); msg != "" {
		t.Fatalf("while disabled must be silent: %q", msg)
	}

	// 重新开启：只报能力开启，不得把 u1/u2 报成新增
	caps = []string{"apps", "callbacks", "media", "memory", "cua", "skills", "mcp", "openapi"}
	msg = run()
	if !strings.Contains(msg, "开启能力 长期记忆") || strings.Contains(msg, "新增记忆") || strings.Contains(msg, "更新记忆") {
		t.Fatalf("enable round must not mass-report memory: %q", msg)
	}

	// 下一轮正常：只报这一轮真的新增的 u3
	writeMem([]MemoryItem{{ID: "u1", Text: "旧记忆"}, {ID: "u2", Text: "关闭期间新增"}, {ID: "u3", Text: "新记忆"}})
	msg = run()
	if !strings.Contains(msg, "新增记忆 user u3") || strings.Contains(msg, "u2") {
		t.Fatalf("normal diff after re-enable wrong: %q", msg)
	}
}
