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

/* <action> 只放准则，不得复制工具机制（参数名、返回字段、动作枚举）。 */
func TestActionSectionHasNoToolMechanics(t *testing.T) {
	sec := actionSection()
	banned := []string{
		"nextOffset", "totalLines", "problems", // 返回字段
		"action=result", "action=send", "action=read", "action=run", // 动作清单
		"tabId", "job 必填", "waitMs", "zoom", "selector", "fullPage", // 参数名
		"__ezOne", "__ezAll", "getComputedStyle", // 内部辅助
		"term_action", "browser_action", // 工具机制细节应下沉到各自 Guide
	}
	for _, b := range banned {
		if strings.Contains(sec, b) {
			t.Errorf("<action> 出现工具机制文本 %q——应只住在工具描述或该工具的 Guide 里", b)
		}
	}
}

/* 提示词里不能出现字面 \n（会印成反斜杠 n 两个字符，破坏排版）。 */
func TestBaseHasNoLiteralBackslashN(t *testing.T) {
	base := buildSystemBase(context.Background(), domain.Settings{},
		osfs.OS{}, domain.ModelsConfig{}, domain.MediaConfig{}, "")
	if strings.Contains(base, `\n`) {
		i := strings.Index(base, `\n`)
		lo := i - 60
		if lo < 0 {
			lo = 0
		}
		t.Fatalf("base 里出现字面 \\n（应是真换行）：…%s…", base[lo:i+20])
	}
}

/* 准则条数收敛：行为逻辑不该无限膨胀。 */
func TestActionSectionConcise(t *testing.T) {
	if n := len([]rune(actionSection())); n > 1500 {
		t.Errorf("<action> 长 %d 字，超过 1500——准则应短，工具细节进 Guide", n)
	}
}

/* 每个需要场景判断的工具都要有自己的 Guide，且不能是空壳。 */
func TestToolGuidesExist(t *testing.T) {
	for name, g := range map[string]string{
		"term":     tools.TermGuide(),
		"browser":  tools.BrowserGuide(),
		"plan":     tools.PlanGuide(),
		"callback": tools.CallbackGuide(),
		"media":    tools.MediaGuide(),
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
	media := tools.MediaGuide()
	for _, param := range []string{"batch_size", "negative_prompt", "image_size", "seed"} {
		if strings.Contains(media, param) {
			t.Errorf("media guide 出现了参数名 %q——那是 media 技能的事", param)
		}
	}
}
