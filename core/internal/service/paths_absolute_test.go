package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/tools"
)

/*
给模型的路径一律绝对。

模型不知道进程 cwd，也没有「相对什么」的基准：给相对路径它只能猜，或者直接
失败（read_file 要求绝对路径）。数据目录在 macOS 上还带空格（Application
Support），拼出来的相对路径也打不开。

内部 fsys 调用用相对路径没关系（fsys 按数据目录解析）；这条护栏只管**会出现在
模型眼前**的路径：system 段、各 guide、工具结果。
*/
func TestWorkspaceSectionPathsAreAbsolute(t *testing.T) {
	/* 不能硬写 /abs/data：Windows 上那不是绝对路径（没盘符），
	   拿它当基准只会把测试本身测挂。用平台自己的临时目录作基准。 */
	base := workspaceSection(t.TempDir(), t.TempDir(), nil)
	for _, line := range strings.Split(base, "\n") {
		if !strings.HasPrefix(line, "# - ") {
			continue
		}
		rest := strings.TrimPrefix(line, "# - ")
		path := strings.TrimSpace(strings.SplitN(rest, "  ", 2)[0])
		if path != "" && !filepath.IsAbs(path) {
			t.Errorf("workspace 段给了相对路径 %q（模型无法解析）", path)
		}
	}
	if strings.Contains(base, "\n# - ./") {
		t.Error("workspace 段出现 ./ 开头的路径")
	}
}

/* 这几个函数的值会直接进 tool 结果，必须是绝对路径。 */
func TestPathHelpersReturnAbsolute(t *testing.T) {
	cases := map[string]string{
		"dataDirAbs()":       dataDirAbs(),
		"absSkillsDir()":     absSkillsDir(),
		`ResolveWorkDir("")`: ResolveWorkDir(""),
	}
	for name, p := range cases {
		if !filepath.IsAbs(filepath.FromSlash(p)) {
			t.Errorf("%s = %q，应为绝对路径", name, p)
		}
	}
}

/*
guide 里不给可照抄的相对路径。

guide 是使用说明：说「放 apps/<名>/」模型会按 cwd 猜，而 cwd 是什么它并不知道。
应该只说概念名（快应用目录 / 技能库），具体绝对路径由 <workspace> 段统一提供
——那里本来就是绝对路径。
*/
func TestGuidesDoNotHandOutRelativePaths(t *testing.T) {
	guides := map[string]string{
		"term":     tools.TermGuide(),
		"browser":  tools.BrowserGuide(),
		"plan":     tools.PlanGuide(),
		"callback": callbacksGuide(context.Background(), osfs.OS{}, ""),
		"media":    mediaGuide(domain.MediaConfig{}),
	}
	banned := []string{".ezloop/", "apps/", "memory/skills/", "workspace/", "./"}
	for name, g := range guides {
		for _, b := range banned {
			if strings.Contains(g, b) {
				t.Errorf("%s guide 出现相对路径 %q——给模型的路径要绝对，或只说概念名", name, b)
			}
		}
	}
}
