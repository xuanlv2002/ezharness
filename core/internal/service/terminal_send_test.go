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

func TestSendLineScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走单行包装")
	}
	cmd := "echo \"unclosed\n# 注释\nfor i in 1 2; do echo $i; done"
	line, cleanup := sendLine(cmd, "abcd")
	defer cleanup()

	if !strings.HasPrefix(line, `"$SHELL" '`) {
		t.Fatalf("应在子进程里跑脚本（source 碰到脚本里的 exit 会杀掉终端），得到 %q", line)
	}
	if strings.Contains(line, ". '") {
		t.Fatalf("不能再 source：脚本里的 exit 会把交互 shell 一起结束，得到 %q", line)
	}
	if !strings.Contains(line, "7777;abcd;") {
		t.Fatalf("缺少哨兵：%q", line)
	}
	if strings.Contains(line, "rm -f") {
		t.Fatalf("发送行不该再跑 rm：清理交给脚本的 trap，行越短折行残片越少：%q", line)
	}
	start := strings.Index(line, "'") + 1
	path := line[start : start+strings.Index(line[start:], "'")]
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读脚本：%v", err)
	}
	if string(body) != "trap 'rm -f -- \"$0\"' EXIT\n"+cmd+"\n" {
		t.Fatalf("脚本内容应为 trap + 原样命令：%q", body)
	}
	/* 整行不含原始换行：发给 PTY 的必须是一行 */
	if strings.Contains(line, "\n") {
		t.Fatalf("发送行不应含换行：%q", line)
	}
}

/* 只改 shell 状态的单行命令留在交互 shell 里（cd/export 才跨命令生效）。 */
func TestSendLineStatefulInShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 走单行包装")
	}
	for _, cmd := range []string{"cd /tmp", "export A=1", "FOO=bar", "cd ~/code", "unset A"} {
		line, cleanup := sendLine(cmd, "tk")
		cleanup()
		if strings.Contains(line, "$SHELL") {
			t.Fatalf("%q 应留在交互 shell，得到 %q", cmd, line)
		}
		if !strings.Contains(line, "{ "+cmd+"; }") {
			t.Fatalf("%q 包装不对：%q", cmd, line)
		}
	}
	/* 带其它动作的就不算「只改状态」 */
	for _, cmd := range []string{"cd /tmp && ls", "export A=1; echo $A", "cd /tmp\npwd"} {
		line, cleanup := sendLine(cmd, "tk")
		cleanup()
		if !strings.Contains(line, "$SHELL") {
			t.Fatalf("%q 应走子进程，得到 %q", cmd, line)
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

/* 终端宽度硬折的长行要拼回逻辑行，行号才和原文对得上。 */
func TestJoinWrapped(t *testing.T) {
	cols := 20
	long := strings.Repeat("a", 20)
	lines := []string{"short", long, strings.Repeat("b", 20), "tail-of-long", "next"}
	got := joinWrapped(lines, cols)
	if len(got) != 3 {
		t.Fatalf("应拼成 3 行，得 %d: %#v", len(got), got)
	}
	if got[1] != long+strings.Repeat("b", 20)+"tail-of-long" {
		t.Fatalf("拼接结果不对：%q", got[1])
	}
	/* 中文按 2 列：10 个汉字写满 20 列 */
	zh := strings.Repeat("中", 10)
	if out := joinWrapped([]string{zh, "续"}, 20); len(out) != 1 || out[0] != zh+"续" {
		t.Fatalf("中文宽度估算不对：%#v", out)
	}
}

/*
真终端里跑一条「脚本自身带 exit 1」的命令：退出码要拿到 1，终端必须还活着。
这是实测踩过的坑——`. script` 时脚本末尾的 exit 1 直接把终端标签弄没了。
*/
func TestSendScriptExitKeepsTerminal(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	dir := t.TempDir()
	script := dir + "/build.sh"
	if err := os.WriteFile(script, []byte("echo building\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-exit-script", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	out, err := s.SendTerm(context.Background(), info.ID, "bash "+script)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "building") {
		t.Fatalf("输出丢了：%q", r.Output)
	}
	if r.ExitCode == nil || *r.ExitCode != 1 {
		t.Fatalf("退出码应为 1：%+v", r.ExitCode)
	}
	/* 终端仍在，且能继续执行 */
	if _, err := s.Get(info.ID); err != nil {
		t.Fatalf("终端不该消失: %v", err)
	}
	out, err = s.SendTerm(context.Background(), info.ID, "echo alive")
	if err != nil || !strings.Contains(out, "alive") {
		t.Fatalf("终端应仍可用: %v %s", err, out)
	}
}

/* 脚本里直接写 exit（不带 bash 前缀）也只在子进程里结束。 */
func TestSendBareExitInScriptSafe(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-bare-exit", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	out, err := s.SendTerm(context.Background(), info.ID, "echo one\nexit 2\necho two")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "one") || strings.Contains(r.Output, "two") {
		t.Fatalf("exit 应结束脚本本身：%q", r.Output)
	}
	if r.ExitCode == nil || *r.ExitCode != 2 {
		t.Fatalf("退出码应为 2：%+v", r.ExitCode)
	}
	if out, err := s.SendTerm(context.Background(), info.ID, "echo alive"); err != nil || !strings.Contains(out, "alive") {
		t.Fatalf("终端应仍可用: %v %s", err, out)
	}
}

/*
真终端里跑一条“会把旧包装弄坏”的命令：多行、未闭合引号后接续行、heredoc、
注释、尾部 & 。旧实现拼成一行发，shell 会卡在 dquote>。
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
	if _, err := s.SendTerm(context.Background(), info.ID, "false"); err != nil {
		t.Fatalf("false 报错: %v", err)
	}
	out, _ = s.SendTerm(context.Background(), info.ID, "echo still-ok")
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "still-ok") {
		t.Fatalf("命令后终端应仍可用：%q", r.Output)
	}
}
