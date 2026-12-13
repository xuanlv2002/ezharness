package service

import (
	"strings"
	"testing"
)

/*
输出整理层的行为锁：这些是「模型能不能读懂」的关键，不是美观问题。

每个用例对应一类真实噪声：命令回显、提示符、成片重复、正常输出里的
"0 errors"误判。
*/
func TestCookStripEchoAndPrompt(t *testing.T) {
	raw := []string{
		`( npm install ); __ez=$?; printf "\033]7777;j1;%s\007" "$__ez"`,
		`7;j1;%s\007" "$__ez"`, // 回显折行后的碎片
		"",
		"added 128 packages in 12s",
		"",
		"xuanlv@xuanlvdeMac-Mini ezharness %",
	}
	got, _ := cookOutput(raw)
	want := []string{"added 128 packages in 12s"}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("回显与提示符应被剥掉: %q", got)
	}
}

/* 长命令回显折成多行时，前面的行看不到 "( " 开头，也得剁掉。 */
func TestCookStripFoldedEcho(t *testing.T) {
	raw := []string{
		`"src/app.ts:42:10 - error TS2304: Cannot find name 'foo'"; echo "0 errors, 0 warnings"; exit 1 )`,
		`; __ez=$?; printf "\033]7777;j1;%s\007" "$__ez"`,
		"warn: deprecated API used",
		"done",
		"xuanlv@xuanlvdeMac-Mini ezharness %",
	}
	got, _ := cookOutput(raw)
	for _, l := range got {
		if strings.Contains(l, "__ez") || strings.Contains(l, "7777;") {
			t.Fatalf("折行回显未剥净: %q", got)
		}
	}
	if len(got) != 2 || got[0] != "warn: deprecated API used" || got[1] != "done" {
		t.Fatalf("剥完后应只剩两行输出: %q", got)
	}
}

/*
输出里本来就有 "__ez" 字样（比如 grep 的结果）时该改怎么办？

	宁可不剥，也不能把输出剁掉——所以只在回显确实存在时才动手。
*/
func TestCookKeepsOutputWithoutEcho(t *testing.T) {
	raw := []string{"hello world", "second line"}
	got, _ := cookOutput(raw)
	if len(got) != 2 || got[0] != "hello world" {
		t.Fatalf("无回显时不应剥第一行: %q", got)
	}
}

/*
提示符识别要保守：输出最后一行以 % 结尾但不像提示符时不能剥。

「进度 100%」这种行如果被当提示符剥掉，模型就看不到最终进度了。
*/
func TestCookPromptDetectionConservative(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{"xuanlv@mac ezharness %", true},
		{"%", true},
		{"/usr/local/bin $", true},              // 提示符尾部只有一个空白分隔
		{"Progress: 100%", false},               // 含冒号
		{"compiled 42 files in 3s 100%", false}, // 多空格排版
		{"done", false},
	}
	for _, c := range cases {
		if got := looksLikePrompt(c.line); got != c.want {
			t.Errorf("looksLikePrompt(%q) = %v, want %v", c.line, got, c.want)
		}
	}
}

/* 成片重复折叠，2 行重复保留（那是正常内容）。 */
func TestCookFoldRepeats(t *testing.T) {
	raw := []string{"build ok", "warn: deprecated api", "warn: deprecated api", "warn: deprecated api", "warn: deprecated api", "done"}
	got, _ := cookOutput(raw)
	if len(got) != 4 {
		t.Fatalf("4 行重复应折叠成 1 行+说明，得 %d 行: %q", len(got), got)
	}
	if !strings.Contains(got[2], "重复 3 次") {
		t.Fatalf("折叠说明不对: %q", got[2])
	}
	if got[3] != "done" {
		t.Fatalf("折叠后后续行应保留: %q", got)
	}

	// 两行重复不折叠
	raw2 := []string{"a", "b", "b", "c"}
	got2, _ := cookOutput(raw2)
	if len(got2) != 4 {
		t.Fatalf("两行重复不该折叠: %q", got2)
	}
}

/* 问题行提取：带页内行号；"0 errors" 这类成功汇总不能误报。 */
func TestCookProblems(t *testing.T) {
	raw := []string{
		"building...",
		"src/a.ts:12:5 error TS2304: Cannot find name 'foo'",
		"src/b.ts:3:1 warning: unused var",
		"0 errors, 0 warnings", // 成功汇总里满屏都是这两个词，不能算问题
		"Build finished",
	}
	got, problems := cookOutput(raw)
	/* warning 不再进 problems（构建日志里动辄几十行，会把真错误淡出），只计数 */
	if len(problems) != 1 {
		t.Fatalf("应拎出 1 条问题，得 %d: %+v", len(problems), problems)
	}
	if problems[0].Line != 2 || !strings.Contains(problems[0].Text, "TS2304") {
		t.Fatalf("第一条问题的行号/内容不对: %+v", problems[0])
	}
	if n := countWarnLines(got); n != 1 {
		t.Fatalf("warning 应计数 1，得 %d", n)
	}
	// 问题行本身仍在输出里（不能被摘走，模型要能看上下文）
	if !strings.Contains(strings.Join(got, "\n"), "TS2304") {
		t.Fatal("问题行不应从输出里删除")
	}
}

/* 「0 errors」排除规则生效。 */
func TestIsProblemLineSkipsSuccessSummary(t *testing.T) {
	for _, s := range []string{"0 errors, 0 warnings", "no errors found", "Errors: 0"} {
		if isProblemLine(s) {
			t.Errorf("%q 不应被当作问题", s)
		}
	}
	for _, s := range []string{"Error: ENOENT: no such file", "FAILED test/a", "panic: nil pointer"} {
		if !isProblemLine(s) {
			t.Errorf("%q 应被当作问题", s)
		}
	}
}

/* 问题行在别的页时，下标要标注全日志行号，避免模型以为本页没问题。 */
func TestProblemsInPageFallback(t *testing.T) {
	all := []problemHit{{Line: 5, Text: "err five"}, {Line: 800, Text: "err eight hundred"}}
	// 本页 1-100 只含第 5 行
	got := problemsInPage(all, 1, 100)
	if len(got) != 1 || got[0].Line != 5 {
		t.Fatalf("页内问题行号应为 5: %+v", got)
	}
	// 本页 200-300 一条都不含 → 回退给全量并标注
	got = problemsInPage(all, 200, 300)
	if len(got) != 2 {
		t.Fatalf("本页无命中应回退给全量: %+v", got)
	}
	if !strings.Contains(got[0].Text, "全日志第") {
		t.Fatalf("回退项应标注真实行号: %+v", got[0])
	}
}
