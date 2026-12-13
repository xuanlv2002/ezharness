package domain

import (
	"encoding/json"
	"slices"
	"testing"
)

/*
安全配置：项在代码里，文件里只有值。三件事必须成立——

1. 老用户的值表里没有某个项（新加的/他没动过的）→ 合并后它在，值是代码默认
2. 值表里有已经不存在的项（工具被删了）→ 合并时忽略，不影响别的
3. 值表损坏/为空/旧格式 → 都能用，最差是回到全默认
*/
func TestToolRulesValuesSeparateFromDefs(t *testing.T) {
	defaults := DefaultToolRules()
	first := defaults[0].Key
	second := defaults[1].Key
	// 找一个默认不是 ask 的项，把它改成 ask，才能验证"用户值生效"。
	// 要避开 first/second——那两个是用来验证"没改过的保持默认"的。
	var target string
	for _, d := range defaults {
		if d.Level != LevelAsk && d.Key != first && d.Key != second {
			target = d.Key
			break
		}
	}

	// 1) 只改一项，其余不在值表里 → 其余全是默认
	merged := MergeToolRules(map[string]ToolRuleValue{target: {Level: LevelAsk}})
	byKey := map[string]ToolRule{}
	for _, r := range merged {
		byKey[r.Key] = r
	}
	if len(merged) != len(defaults) {
		t.Fatalf("合并后必须是完整表: %d vs %d", len(merged), len(defaults))
	}
	if byKey[target].Level != LevelAsk {
		t.Errorf("用户改过的项应生效: %s = %s", target, byKey[target].Level)
	}
	if !sameRule(byKey[first], defaults[0]) || !sameRule(byKey[second], defaults[1]) {
		t.Errorf("没改过的项应保持默认")
	}

	// 2) 值表里有不存在的键：被忽略
	merged = MergeToolRules(map[string]ToolRuleValue{
		"gone_tool:old_action": {Level: LevelAuto},
		target:                 {Level: LevelAsk},
	})
	for _, r := range merged {
		if r.Key == "gone_tool:old_action" {
			t.Fatal("不存在的项不应出现在合并结果里")
		}
	}
	if !sameRule(merged[0], defaults[0]) {
		t.Error("坏键不应影响其他项")
	}

	// 3) 空/nil 值表：全默认
	if got := MergeToolRules(nil); !sameRules(got, defaults) {
		t.Error("nil 值表应得到全默认")
	}

	// 4) 非法档位（前端绕过/文件手改）：该项回落默认，不 panic
	merged = MergeToolRules(map[string]ToolRuleValue{"read_file": {Level: "bogus"}})
	for _, r := range merged {
		if r.Key == "read_file" && r.Level != LevelAuto {
			t.Errorf("非法档位应回落默认，得 %s", r.Level)
		}
	}
}

/* Diff 是 Merge 的逆：合并后再算差异，得到的就是当初的值表（去掉与默认相同的）。 */
func TestToolRulesDiffInverse(t *testing.T) {
	values := map[string]ToolRuleValue{
		"terminal":            {Level: LevelAsk, List: []string{"ls"}},
		"browser_action:eval": {Level: LevelAuto},
		"term_action:send":    {Level: LevelAuto, List: []string{"npm", "go"}},
	}
	merged := MergeToolRules(values)
	got := DiffToolRules(merged)
	if len(got) != len(values) {
		t.Fatalf("差异应只剩改过的项: %d vs %d", len(got), len(values))
	}
	for k, v := range values {
		g, ok := got[k]
		if !ok || g.Level != v.Level || !slices.Equal(g.List, v.List) {
			t.Errorf("%s: 往返后不一致: %+v vs %+v", k, g, v)
		}
	}
	// 与默认相同的项不进差异
	if d := DiffToolRules(DefaultToolRules()); len(d) != 0 {
		t.Errorf("全默认时差异应为空，得 %d 项", len(d))
	}
}

/* 值表文件的解析：新格式对象 / 旧格式数组（一次性迁移）/ 损坏。 */
func TestLoadToolRuleValues(t *testing.T) {
	// 新格式
	v := LoadToolRuleValues([]byte(`{"terminal":{"level":"ask","list":["ls"]}}`))
	if v["terminal"].Level != LevelAsk || len(v["terminal"].List) != 1 {
		t.Fatalf("新格式解析错: %+v", v)
	}
	// 旧格式：完整表数组——用户以前改过的不能丢
	legacy, _ := json.Marshal(DefaultToolRules()[:3])
	v = LoadToolRuleValues(legacy)
	if len(v) != 3 {
		t.Fatalf("旧格式应逐行读入，得 %d 项", len(v))
	}
	// 损坏
	if v = LoadToolRuleValues([]byte(`{not json`)); v != nil {
		t.Fatal("损坏文件应视为没有改过任何项")
	}
	// 空文件
	if v = LoadToolRuleValues(nil); v != nil {
		t.Fatal("空文件应视为没有改过任何项")
	}
}

/* 配置项定义：每项都有说明、顺序、名单类型；与运行时表一一对应。 */
func TestToolRuleDefsComplete(t *testing.T) {
	defs := DefaultToolRuleDefs()
	if len(defs) != len(DefaultToolRules()) {
		t.Fatalf("定义数应等于规则数")
	}
	seen := map[string]bool{}
	for i, d := range defs {
		if d.Order != i {
			t.Errorf("%s: 顺序应等于书写顺序", d.Key)
		}
		if d.Desc == "" {
			t.Errorf("%s: 配置项缺说明（安全页会显示空白行）", d.Key)
		}
		if d.ListKind != ListKindOf(d.Key) {
			t.Errorf("%s: 名单类型不一致", d.Key)
		}
		if seen[d.Key] {
			t.Errorf("%s: 重复", d.Key)
		}
		seen[d.Key] = true
	}
	// 可执行动作必须有定义且能配命令白名单——它曾被前端的硬编码漏掉
	var send *ToolRuleDef
	for i := range defs {
		if defs[i].Key == "term_action:send" {
			send = &defs[i]
		}
	}
	if send == nil {
		t.Fatal("term_action:send 应有配置项定义")
	}
	if send.ListKind != "command" {
		t.Errorf("term_action:send 应支持命令名单，得 %q", send.ListKind)
	}
}

/* sameRule 比较两条策略是否相同（ToolRule 含切片，不能直接 ==）。 */
func sameRule(a, b ToolRule) bool {
	return a.Key == b.Key && a.Level == b.Level && slices.Equal(a.List, b.List)
}

/* sameRules 比较两张策略表是否逐项相同。 */
func sameRules(a, b []ToolRule) bool {
	return len(a) == len(b) && slices.EqualFunc(a, b, sameRule)
}
