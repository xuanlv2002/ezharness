package service

import (
	"context"
	"strings"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/tools"
)

/*
三层分工的防漂移护栏。三者各管一件事，混在一起必然漂移：

  1. 工具描述（tools/*.go）：工具**是什么**——动作、参数、返回。
  2. Guide（tools.XxxGuide()）：**何时用哪个**、坑在哪。
  3. <action>（本包）：agent 自身的**行为逻辑**——怎么接任务、怎么做决定。

历史上 term_ 的用法同时在 <action> 与工具描述里写过近千字，工具把 offset
改成 from 之后，base 立刻变成过期指引，模型看到两份矛盾的说法。
*/

/* <action> 只放 ezharness 自己的行为逻辑，不写插件的事。 */
func TestActionSectionHasNoToolMechanics(t *testing.T) {
	sec := actionSection()
	banned := []string{
		// 参数名、返回字段、动作枚举
		"nextOffset", "totalLines", "problems", "action=result", "action=send",
		"action=read", "action=run", "tabId", "job 必填", "waitMs", "zoom",
		"selector", "fullPage", "__ezOne", "__ezAll", "getComputedStyle",
		// 工具触发时机与坑（应住 Guide）
		"term_action", "browser_action", "装依赖", "npm ping", "像素坐标",
		"MCP", "task 分身", "ask_user", "load_skill",
	}
	for _, b := range banned {
		if strings.Contains(sec, b) {
			t.Errorf("<action> 出现插件层面的内容 %q——触发时机归 Guide，参数归描述，怎么用归技能", b)
		}
	}
}

/* 提示词里不能出现字面 \n（会印成反斜杠 n 两个字符，破坏排版）。 */
func TestBaseHasNoLiteralBackslashN(t *testing.T) {
	base := buildSystemBase(context.Background(), domain.Settings{},
		osfs.OS{}, domain.ModelsConfig{})
	if strings.Contains(base, `\n`) {
		i := strings.Index(base, `\n`)
		lo := i - 60
		if lo < 0 {
			lo = 0
		}
		t.Fatalf("base 里出现字面 \\n（应是真换行）：…%s…", base[lo:i+20])
	}
}

/* 准则必须短：能写成四、五条就不写十条。 */
func TestActionSectionConcise(t *testing.T) {
	if n := len([]rune(actionSection())); n > 800 {
		t.Errorf("<action> 长 %d 字，超过 800——这里只放行为逻辑与风格，插件的事去 Guide", n)
	}
}

/* 每个需要场景判断的工具都要有自己的 Guide，且不能是空壳。 */
func TestToolGuidesExist(t *testing.T) {
	for name, g := range map[string]string{
		"apps":     appsGuide(osfs.OS{}),
		"term":     tools.TermGuide(),
		"browser":  tools.BrowserGuide(),
		"plan":     tools.PlanGuide(),
		"callback": callbacksGuide(context.Background(), osfs.OS{}, ""),
		"media":    mediaGuide(domain.MediaConfig{}),
	} {
		if !strings.Contains(g, "<tool-guide>") || !strings.Contains(g, "</tool-guide>") {
			t.Errorf("%s guide 缺 <tool-guide> 标签", name)
		}
		if n := len([]rune(g)); n < 150 {
			t.Errorf("%s guide 只有 %d 字，太薄（应含何时用/坑在哪）", name, n)
		}
	}
}

/*
Guide 之间不许重复：一个场景只在一个 guide 里说。

终端与浏览器的“接管后停下”是同一句话，各自写一次可以（同工具语义），
但“怎么读日志”“怎么核样式”这类必须唯一归属。
*/
func TestGuidesAreNotDuplicated(t *testing.T) {
	term, browser := tools.TermGuide(), tools.BrowserGuide()
	// 读日志只属于终端
	if strings.Contains(browser, "problems") {
		t.Error("browser guide 混进了终端日志读法（problems）")
	}
	// 核样式只属于浏览器
	if strings.Contains(term, "getComputedStyle") || strings.Contains(term, "截图") {
		t.Error("term guide 混进了浏览器核样式/截图说明")
	}
	// 生成参数只属于 media 技能，guide 里不该有参数表
	media := mediaGuide(domain.MediaConfig{})
	for _, param := range []string{"batch_size", "negative_prompt", "image_size", "seed"} {
		if strings.Contains(media, param) {
			t.Errorf("media guide 出现了参数名 %q——那是 media 技能的事", param)
		}
	}
}
