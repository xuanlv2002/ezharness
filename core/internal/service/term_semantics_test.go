package service

import (
	"encoding/json"
	"strings"
	"testing"
)

/* termLog：ANSI 与 \r 的处理、绝对行号、alt-screen 隔离、按行切片。 */
func TestTermLogBasics(t *testing.T) {
	l := newTermLog(100)
	l.write([]byte("\x1b[32mhello\x1b[0m world\r\n"))
	l.write([]byte("second line\n"))
	got := l.all()
	if len(got) != 2 || got[0] != "hello world" || got[1] != "second line" {
		t.Fatalf("行内容与 ANSI 剥离不对: %#v", got)
	}

	/* 当前未换行的行也算最后一行（提示符 / Password: ） */
	l.write([]byte("Password: "))
	if l.lastNo() != 3 {
		t.Fatalf("未换行行应为第 3 行，得 %d", l.lastNo())
	}
	if last := l.all(); last[len(last)-1] != "Password: " {
		t.Fatalf("最后一行应是当前行: %#v", last)
	}
}

/* \r 回到行首重写：进度条只留最终形态；\b 退格删一个字符。 */
func TestTermLogCarriageReturnAndBackspace(t *testing.T) {
	l := newTermLog(10)
	l.write([]byte("progress 10%\rprogress 100%\n"))
	if got := l.all()[0]; got != "progress 100%" {
		t.Fatalf("\\r 应重写当前行，得 %q", got)
	}
	l.write([]byte("ab\bc\n"))
	lines := l.all()
	if lines[len(lines)-1] != "ac" {
		t.Fatalf("\\b 应删掉一个字符，得 %q", lines[len(lines)-1])
	}
}

/* 长行不被折：1500 字符就是一行，行号与窗口宽度无关。 */
func TestTermLogLongLineSingleRow(t *testing.T) {
	l := newTermLog(10)
	long := strings.Repeat("x", 1500)
	l.write([]byte(long + "\nnext\n"))
	lines := l.all()
	if len(lines) != 2 {
		t.Fatalf("长行应只占一行，实际 %d 行", len(lines))
	}
	if len([]rune(lines[0])) != 1500 {
		t.Fatalf("长行内容被改动了，长度 %d", len([]rune(lines[0])))
	}
}

/* alt-screen（vim/less）期间的内容不进日志。 */
func TestTermLogAltScreenSkipped(t *testing.T) {
	l := newTermLog(10)
	l.write([]byte("before\n"))
	l.write([]byte("\x1b[?1049h"))
	l.write([]byte("fulla screen redraw\nmore\n"))
	l.write([]byte("\x1b[?1049l"))
	l.write([]byte("after\n"))
	lines := l.all()
	if len(lines) != 2 || lines[0] != "before" || lines[1] != "after" {
		t.Fatalf("alt-screen 内容不该进日志: %#v", lines)
	}
}

/* 环形裁掉最旧行时，绝对行号仍然正确、slice 能按绝对行号取到。 */
func TestTermLogTrimKeepsAbsoluteNumbers(t *testing.T) {
	l := newTermLog(3)
	for i := 0; i < 10; i++ {
		l.write([]byte("line\n"))
	}
	if got := l.firstNo(); got != 8 {
		t.Fatalf("裁到 3 行后最早应是第 8 行，得 %d", got)
	}
	if got := l.lastNo(); got != 10 {
		t.Fatalf("最后应是第 10 行，得 %d", got)
	}
	lines, start, dropped := l.slice(9, 2)
	if dropped || start != 9 || len(lines) != 2 {
		t.Fatalf("slice(9,2) 应取到第 9-10 行: start=%d dropped=%v lines=%v", start, dropped, lines)
	}
	_, start, dropped = l.slice(1, 5)
	if !dropped || start != 8 {
		t.Fatalf("取被裁掉的行应标记 dropped 并从第 8 行起: start=%d dropped=%v", start, dropped)
	}
}

/* 分级：error 进 problems，warning 只计数，成功汇总（0 errors）不算问题。 */
func TestClassify(t *testing.T) {
	lines := []string{
		"building...",
		"src/a.ts:12:5 error TS2304: Cannot find name 'foo'",
		"WARN: deprecated api",
		"warning: unused var",
		"0 errors, 0 warnings",
		"FAILED to link",
		"done",
	}
	probs, warns := classify(lines, 100)
	if len(probs) != 2 {
		t.Fatalf("应有 2 条问题，得 %d: %+v", len(probs), probs)
	}
	if probs[0].Line != 101 || !strings.Contains(probs[0].Text, "TS2304") {
		t.Fatalf("第一条问题行号/内容不对: %+v", probs[0])
	}
	if probs[1].Line != 105 {
		t.Fatalf("第二条问题行号应为 105（绝对行号）: %+v", probs[1])
	}
	if warns != 2 {
		t.Fatalf("warning 应计数 2，得 %d", warns)
	}
}

/* send 的输出超 260 行时只回头 40 + 尾 200，并说明总共多少行。 */
func TestShapeSendOutput(t *testing.T) {
	small := make([]string, sendKeepMax)
	for i := range small {
		small[i] = "line"
	}
	if text, note := shapeSendOutput(small); strings.Contains(text, "已省略") || note != "" {
		t.Fatalf("上限内不该整形：note=%q", note)
	}

	big := make([]string, sendKeepMax+100)
	for i := range big {
		big[i] = string(rune('a'+i%26)) + strings.Repeat("x", i%7)
	}
	big[0] = "HEAD-0"
	big[len(big)-1] = "TAIL-LAST"
	text, note := shapeSendOutput(big)
	lines := strings.Split(text, "\n")
	if len(lines) != sendKeepHead+sendKeepTail+1 {
		t.Fatalf("整形后行数 %d，期望 %d", len(lines), sendKeepHead+sendKeepTail+1)
	}
	if lines[0] != "HEAD-0" || lines[len(lines)-1] != "TAIL-LAST" {
		t.Fatalf("头尾不正确：%q ... %q", lines[0], lines[len(lines)-1])
	}
	if !strings.Contains(lines[sendKeepHead], "已省略") || !strings.Contains(lines[sendKeepHead], "read") {
		t.Fatalf("中间应给省略说明与 read 指引：%q", lines[sendKeepHead])
	}
	if !strings.Contains(note, "共 360 行") {
		t.Fatalf("note 应带总行数：%q", note)
	}
}

/* read 的行号、problems 行号与 read from= 一致（用日志直接验证）。 */
func TestReadTermLineNumbersMatch(t *testing.T) {
	l := newTermLog(100)
	for i := 0; i < 60; i++ {
		if i == 20 || i == 40 || i == 50 {
			l.write([]byte("ERROR something failed\n"))
		} else if i == 30 || i == 45 {
			l.write([]byte("WARN deprecated\n"))
		} else {
			l.write([]byte("line\n"))
		}
	}
	probs, warns := classify(l.all(), l.firstNo())
	if len(probs) != 3 {
		t.Fatalf("应有 3 条 ERROR，得 %d: %+v", len(probs), probs)
	}
	if warns != 2 {
		t.Fatalf("应有 2 条 WARN，得 %d", warns)
	}
	// 命中行号 → slice 取到的就是那条 ERROR
	for _, p := range probs {
		got, _, _ := l.slice(p.Line, 1)
		if len(got) != 1 || !strings.Contains(got[0], "ERROR") {
			t.Fatalf("problems 行号 %d 与日志不一致: %#v", p.Line, got)
		}
	}
}

/* 结果 JSON 的结构：绝对行号分页 + problems 带行号 + warnings 计数。 */
func TestTermResultJSONShape(t *testing.T) {
	info := TermInfo{ID: "t1", Name: "n"}
	probs := []problemHit{{Line: 12, Text: "ERROR x"}}
	out := termResultPagedProblems(info, "a\nb", "note", 100, 11, 12, probs, 3, false)
	var r termResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("json: %v", err)
	}
	if r.TotalLines != 100 || r.Range != "11-12/100" || r.NextOffset != 90 {
		t.Fatalf("分页字段不对: %+v", r)
	}
	if len(r.Problems) != 1 || !strings.HasPrefix(r.Problems[0], "12: ") {
		t.Fatalf("problems 应带绝对行号: %+v", r.Problems)
	}
	if r.Warnings != 3 {
		t.Fatalf("warnings 应为 3: %+v", r)
	}
	for _, f := range []string{"exitCode"} {
		if strings.Contains(out, f) {
			t.Fatalf("不再返回 %s: %s", f, out)
		}
	}
}

/*
T12 实测回归：heredoc 里的注释带 error 字样，不能进 problems。

关键在于首行回显带提示符（`user@host dir % python3 - <<'PY'`）、续行带 PS2
前缀（`heredoc> # 注释`），用相等比对永远对不上，回显剥不掉 → 误报。
*/
func TestClassifySkipsEchoWithPromptAndPS2(t *testing.T) {
	cmd := "python3 - <<'PY'\n# 这里只是注释，不是 error\nprint('result: 42')\nPY"
	echo := echoOf(cmd)
	lines := []string{
		"xuanlv@host dir % python3 - <<'PY'",
		"heredoc> # 这里只是注释，不是 error",
		"heredoc> print('result: 42')",
		"heredoc> PY",
		"result: 42",
	}
	probs, warns := classifySkipping(lines, 60, echo)
	if len(probs) != 0 {
		t.Fatalf("注释里的 error 不该进 problems: %+v", probs)
	}
	if warns != 0 {
		t.Fatalf("也不该计入 warnings: %d", warns)
	}
}

/* atPrompt：结果带 atPrompt=true 且 note 写明已回提示符（命令结束信号）。 */
func TestTermResultAtPromptFlag(t *testing.T) {
	info := TermInfo{ID: "t1", Name: "n"}
	out := termResultPagedProblems(info, "C:\\dir>", "", 10, 1, 10, nil, 0, true)
	var r termResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("json: %v", err)
	}
	if !r.AtPrompt {
		t.Fatalf("atPrompt 应为 true: %s", out)
	}
	if !strings.Contains(r.Note, "已回到提示符") {
		t.Fatalf("note 应说明已回提示符: %q", r.Note)
	}
}

/* looksLikePrompt：识别常见提示符，不误认普通输出行。 */
func TestLooksLikePrompt(t *testing.T) {
	yes := []string{"C:\\Users\\guy\\Desktop> ", "D:\\work>", "PS C:\\Users>", "user@host dir % ", "$ ", "me@box:~$ ", "# "}
	for _, s := range yes {
		if !looksLikePrompt(s) {
			t.Errorf("应识别为提示符: %q", s)
		}
	}
	no := []string{"", "✓ built in 25.43s", "dist/assets/index.js 1.7 MB", "<div class=\"x\">", "error: 3 errors found", strings.Repeat("a", 300) + ">"}
	for _, s := range no {
		if looksLikePrompt(s) {
			t.Errorf("不该当成提示符: %q", s)
		}
	}
}

/* 真错误仍要报出来：回显剥除不能误伤输出。 */
func TestClassifyKeepsRealError(t *testing.T) {
	echo := echoOf("make build")
	lines := []string{
		"host % make build",
		"make: *** No rule to make target `x'.  Stop.",
		"error: something failed",
	}
	probs, _ := classifySkipping(lines, 1, echo)
	if len(probs) == 0 {
		t.Fatal("真错误行不能被回显剥除吃掉")
	}
}
