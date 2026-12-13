package service

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

/* 命令必须落成脚本文件再 source：内容原样、含引号/换行不受终端行编辑影响。 */
func TestSendLineScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走单行包装")
	}
	cmd := "echo \"unclosed\n# 注释\nfor i in 1 2; do echo $i; done"
	line, cleanup := sendLine(cmd, "abcd")
	defer cleanup()

	if !strings.HasPrefix(line, ". '") {
		t.Fatalf("应走 source 脚本，得到 %q", line)
	}
	if !strings.Contains(line, "7777;abcd;") {
		t.Fatalf("缺少哨兵：%q", line)
	}
	if !strings.Contains(line, "rm -f") {
		t.Fatalf("应在命令后删除脚本：%q", line)
	}
	start := strings.Index(line, "'") + 1
	path := line[start : start+strings.Index(line[start:], "'")]
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读脚本：%v", err)
	}
	if string(body) != cmd+"\n" {
		t.Fatalf("脚本内容应原样：%q", body)
	}
	/* 整行不含原始换行：发给 PTY 的必须是一行 */
	if strings.Contains(line, "\n") {
		t.Fatalf("发送行不应含换行：%q", line)
	}
}

func TestShellExitsShell(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{"exit", "exit"},
		{"exit 3", "exit"},
		{"cd /tmp && exit 1", "exit"},
		{"echo hi; exit", "exit"},
		{"(exit 3)", "exit"},
		{"logout", "logout"},
		{"bash -c 'exit 3'", ""},
		{"echo 'a; exit'", ""},
		{"grep -n exit app.log", ""},
		{"exit_code=1; echo $exit_code", ""},
		{"cat > f <<EOF\nhello\nEOF", ""},
	}
	for _, c := range cases {
		if got := shellExitsShell(c.cmd); got != c.want {
			t.Errorf("%q → %q，期望 %q", c.cmd, got, c.want)
		}
	}
}

func TestShapeSendOutput(t *testing.T) {
	// 上限内原样
	small := make([]string, sendKeepMax)
	for i := range small {
		small[i] = "line"
	}
	if text, note := shapeSendOutput(small); strings.Contains(text, "已省略") || note != "" {
		t.Fatalf("上限内不该整形：note=%q", note)
	}

	// 超上限：头 40 + 尾 200 + 一行省略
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
	if !strings.Contains(lines[sendKeepHead], "已省略") || !strings.Contains(lines[sendKeepHead], "grep -n") {
		t.Fatalf("中间应给省略说明与 grep 指引：%q", lines[sendKeepHead])
	}
	if !strings.Contains(note, "输出共 360 行") {
		t.Fatalf("note 应带总行数：%q", note)
	}
}

/*
真终端里跑一条“会把旧包装弄坏”的命令：多行、未闭合引号后接续行、heredoc、
注释、尾部 & 。旧实现拼成一行发，shell 会卡在 dquote>；现在落脚本再 source。
*/
func TestSendMultilineCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-multiline", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	cmd := "echo \"line1\nline2\" # 注释里带 ' 单引号\nfor i in 1 2; do echo \"n=$i\"; done\ncat <<EOF\nheredoc-ok\nEOF"
	out, err := s.SendTerm(context.Background(), info.ID, cmd)
	if err != nil {
		t.Fatalf("多行命令报错: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	for _, want := range []string{"line1", "line2", "n=1", "n=2", "heredoc-ok"} {
		if !strings.Contains(r.Output, want) {
			t.Fatalf("输出缺 %q：%q", want, r.Output)
		}
	}
	if r.ExitCode == nil || *r.ExitCode != 0 {
		t.Fatalf("退出码应为 0：%+v", r.ExitCode)
	}

	/* 真失败要拿到真实退出码（且没卡在续行提示） */
	out, err = s.SendTerm(context.Background(), info.ID, "echo before\nfalse\necho after")
	if err != nil {
		t.Fatalf("多行失败命令报错: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &r)
	if r.ExitCode == nil || *r.ExitCode != 0 {
		/* 末行 echo 成功，整组退出码应为 0（与 shell 自身一致） */
		t.Fatalf("末行成功时退出码应为 0：%+v", r.ExitCode)
	}
	if _, err := s.SendTerm(context.Background(), info.ID, "false"); err != nil {
		t.Fatalf("false 报错: %v", err)
	}
	out, _ = s.SendTerm(context.Background(), info.ID, "echo still-ok")
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "still-ok") {
		t.Fatalf("命令后终端应仍可用：%q", r.Output)
	}
}
