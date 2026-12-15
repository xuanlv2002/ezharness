package service

import (
	"context"
	"strings"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/tools"
)

func allCapsOff() []string {
	return []string{"apps", "callbacks", "media", "memory", "cua", "term", "browser"}
}

/* 关闭全部能力后 system base 不再出现对应段与技能（防幻觉：段/技能提到的工具确实不存在）。 */
func TestBuildSystemBaseWithoutCapabilities(t *testing.T) {
	chdirTemp(t)
	st := domain.Settings{DisabledCapabilities: allCapsOff()}
	base := buildSystemBase(context.Background(), st, osfs.OS{}, domain.ModelsConfig{})

	for _, gone := range []string{
		"<memory>", "<apps>", "<callbacks>", "<media>", "<skills>", "<local_api>",
		"app://", "quick-app", "callback 技能", "media」技能", "load_skill media",
	} {
		if strings.Contains(base, gone) {
			t.Errorf("能力全关后 base 仍含 %q:\n%s", gone, base)
		}
	}
	for _, keep := range []string{"你是 ezharness", "<workspace>", "<action>", "<output>",
		"<$supper_url>https://example.com/report</$supper_url>", "<$supper_url>file://C:/"} {
		if !strings.Contains(base, keep) {
			t.Errorf("能力全关后 base 缺少核心段 %q", keep)
		}
	}
}

/*
base 的超链接示例是固定基础段，不随能力开关变化；各能力产物的入口
（app://、term://、browser://）归对应 guide，不会因开关从 base 消失或出现。
*/
func TestOutputSectionHyperlinksNotCapabilityGated(t *testing.T) {
	full := outputSection()
	for _, keep := range []string{"https://example.com/report", "file://C:/"} {
		if !strings.Contains(full, keep) {
			t.Errorf("基础 output 段缺少固定入口示例 %q", keep)
		}
	}
	for _, s := range []string{"app://", "term://", "browser://"} {
		if strings.Contains(full, s) {
			t.Errorf("base 不应包含能力产物入口 %q（应归对应 guide）", s)
		}
	}
	if !strings.Contains(appsGuide(osfs.OS{}), "app://") ||
		!strings.Contains(tools.TermGuide(), "term://") ||
		!strings.Contains(tools.BrowserGuide(), "browser://") {
		t.Error("各能力 guide 应给出自己的产物入口样式")
	}
}
