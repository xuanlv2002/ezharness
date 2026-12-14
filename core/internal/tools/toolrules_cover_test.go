package tools

import (
	"strings"
	"testing"

	"ezharness/core/internal/domain"
)

/*
安全策略表护栏：每个「带 action 的工具」的全部 action 必须在 DefaultToolRules
里各有一条键，反之表里不能有工具已不存在的键。

为什么要有这个测试：审批表靠人肉同步过，漏了不会有任何报错——漏登记的动作
在安全页看不到、也没法配置，运行时静默按「未知工具一律审批」处理；反过来
工具删了键还留着，就成没人敢删的死配置。此后新增/删除工具或 action，改了
实现没同步安全表，这里直接红。
*/
func TestToolRulesCoverActions(t *testing.T) {
	/* 工具名 → 该工具导出的 action 清单（与各自 switch 分支同源） */
	actioned := map[string][]string{
		"term_tab":       TermTabActions,
		"term_action":    TermActionActions,
		"browser_tab":    BrowserTabActions,
		"browser_action": BrowserActionActions,
		"media":          MediaActions,
		"callback":       CallbackActions,
		"plan":           PlanActions,
		"computer":       ComputerActions,
	}
	/* mcp_router 的 action 在 ezloop 里，这里照抄它声明的枚举 */
	actioned["mcp_router"] = []string{"mcp_list", "tool_list", "tool_call"}

	rules := domain.DefaultToolRules()
	keys := map[string]bool{}
	for _, r := range rules {
		if keys[r.Key] {
			t.Errorf("安全表有重复键 %q", r.Key)
		}
		keys[r.Key] = true
	}

	/* 1) 每个 action 都要能配到策略：要么有逐 action 的键，要么该工具有
	   整工具一档的键（term_tab/browser_tab 就是整工具一档，list 在代码里
	   恒免审）。两者都没有 = 安全页看不到、无法配置。 */
	for tool, actions := range actioned {
		if tool == "mcp_router" {
			if !keys["mcp.*"] {
				t.Errorf("安全表缺少 mcp.*（mcp_router 的统一策略键）")
			}
			continue
		}
		whole := keys[tool]
		for _, a := range actions {
			if keys[tool+":"+a] || whole {
				continue
			}
			t.Errorf("安全表缺少 %q（工具 %s 也没有整工具键）——action %q 没有对应审批策略，安全页看不到、无法配置", tool+":"+a, tool, a)
		}
	}

	/* 2) 表里的「工具:action」键，action 必须真实存在 */
	prefix := map[string]string{}
	for tool := range actioned {
		prefix[tool] = tool
	}
	for key := range keys {
		tool, action, found := strings.Cut(key, ":")
		if !found {
			continue
		}
		if tool == "mcp" { // mcp.*
			continue
		}
		actions, ok := actioned[tool]
		if !ok {
			t.Errorf("安全表键 %q 指向的工具没有 action 清单（工具已删？或忘了导出 Actions）", key)
			continue
		}
		hit := false
		for _, a := range actions {
			if a == action {
				hit = true
			}
		}
		if !hit {
			t.Errorf("安全表键 %q 的 action 已不存在（工具 %s 现有 action: %s），删掉这行", key, tool, strings.Join(actions, ", "))
		}
	}
}
