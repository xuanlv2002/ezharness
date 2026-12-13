package service

import (
	"context"
	"strings"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
)

/*
提示词防漂移护栏：<action> 只放准则，不复制工具机制。

判据很直接：action 段里不该出现参数名、action 枚举、返回字段这类「住在工具
描述里的事实」。一旦有人图省事把 term_action 的用法再抄进 base，这里就红——
两处同述一件事，改工具时必然只改一处，模型看到的就是过期指引。

历史教训：term_ 系的用法曾在 <action> 里撑到近千字，与工具描述完全重复，
后者的参数一改（offset→from、加了 problems），base 就立刻变成错的。
*/
func TestActionSectionHasNoToolMechanics(t *testing.T) {
	sec := actionSection()
	// 这些词只应出现在工具描述里（参数名、返回字段、action 枚举细节）
	banned := []string{
		"nextOffset", "totalLines", "problems", // 返回字段
		"action=result", "action=send", "action=read", "action=run", // 动作清单
		"tabId", "job 必填", "waitMs", "zoom", // 参数名
		"__ezOne", "__ezAll", "getComputedStyle", // 内部辅助/写法
	}
	for _, b := range banned {
		if strings.Contains(sec, b) {
			t.Errorf("<action> 出现工具机制文本 %q——应只住在工具描述里（改一处，不两处）", b)
		}
	}
}

/* <action> 不能有字面 \n（提示词里会出现反斜杠 n 两个字符，破坏排版）。 */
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

/* 准则条数收敛：做事规则不该无限膨胀。 */
func TestActionSectionConcise(t *testing.T) {
	sec := actionSection()
	if n := len([]rune(sec)); n > 1600 {
		t.Errorf("<action> 长 %d 字，超过 1600——准则应短，细则进工具描述或技能", n)
	}
}
