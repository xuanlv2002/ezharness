package service

/*
Windows 侧输入语义的回归测试。

前几条是纯函数（任何平台都跑）；后几条起真 shell，固定的是 2.2.1 在 Windows
上踩到的三个真问题：^C 停不住前台命令、多行被拼成一条、call 一个带 exit 的
.bat 让 shell 退出却没有任何提示。
*/

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

/* 单行输入一个字节都不能改：多行才拆。 */
func TestSplitPasteKeepsSingleLine(t *testing.T) {
	in := []byte("echo hi\r")
	got := splitPaste(in)
	if len(got) != 1 || string(got[0]) != "echo hi\r" {
		t.Fatalf("单行应原样返回，得 %q", got)
	}
}

/*
多行：每行都要带 \r 提交，且末尾的空行不额外产生一次回车
（粘贴一段以换行结尾的多行文本，不该多敲一次回车把下一条命令带出去）。
*/
func TestSplitPasteMultiLine(t *testing.T) {
	got := splitPaste([]byte("echo a\nfor i in 1 2; do echo n=$i; done\n"))
	if len(got) != 2 {
		t.Fatalf("应拆成 2 行，得 %d：%q", len(got), got)
	}
	for i, want := range []string{"echo a\r", "for i in 1 2; do echo n=$i; done\r"} {
		if string(got[i]) != want {
			t.Fatalf("第 %d 行 = %q，想要 %q", i, got[i], want)
		}
	}
	// CRLF 归一：不能出现 \r\r
	got = splitPaste([]byte("a\r\nb"))
	if string(got[0]) != "a\r" || string(got[1]) != "b\r" {
		t.Fatalf("CRLF 应归一，得 %q", got)
	}
}

/* cd 目标解析：Windows 的 /d 开关、带引号的路径都要能认出来。 */
func TestCdTarget(t *testing.T) {
	cases := map[string]string{
		`cd /tmp`:                           "/tmp",
		`cd /d D:\proj`:                     `D:\proj`,
		`cd /d "C:\Users\guy\My Docs"`:      `C:\Users\guy\My Docs`,
		`echo x && cd C:\Users\guy\Desktop`: `C:\Users\guy\Desktop`,
		`set FOO=bar`:                       "",
		`echo "cd /notthis"`:                "",
		`dir C:\nonexistent-dir-xyz`:        "",
		`cd /d C:\Users\guy\a && dir`:       `C:\Users\guy\a`,
		`cd ..`:                             "..",
		`  cd  "C:\Program Files"  `:        `C:\Program Files`,
	}
	for cmd, want := range cases {
		if got := cdTarget(cmd); got != want {
			t.Errorf("cdTarget(%q) = %q，想要 %q", cmd, got, want)
		}
	}
}

/*
	^C 要真能停住前台命令。

Windows 上 ConPTY 不把 0x03 变成控制台 Ctrl+C 事件，光写这个字节命令照跑、
提示符不回来（这正是 2.2.1 里踩到的 bug）。这里用一条 30 秒的 ping 验证：
send ^C 之后，shell 必须在一两秒内回到可接受新命令的状态。
*/
func TestCtrlCStopsForegroundCommand(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows 专有：Unix 由 PTY 行规程把 0x03 转成 SIGINT")
	}
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-ctrlc", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	if _, err := s.SendTerm(context.Background(), info.ID, "ping -n 30 127.0.0.1", 1200); err != nil {
		t.Fatalf("起 ping: %v", err)
	}
	// ^C：纯控制输入，不补回车
	if _, err := s.SendTerm(context.Background(), info.ID, `\u0003`, 1500); err != nil {
		t.Fatalf("发 ^C: %v", err)
	}
	// 兜底结束进程需要一点时间，再给它一条命令看 shell 是否活着
	time.Sleep(600 * time.Millisecond)
	out, err := s.SendTerm(context.Background(), info.ID, "echo after-ctrlc", 1500)
	if err != nil {
		t.Fatalf("^C 后 send: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "after-ctrlc") {
		t.Fatalf("^C 之后 shell 应能继续用，得 %q（note=%q）", r.Output, r.Note)
	}
	// ping 还在刷回复行就说明没停住
	if strings.Contains(r.Output, "字节=32") {
		t.Fatalf("ping 仍在输出，说明 ^C 没停住前台进程：%q", r.Output)
	}
}

/* 多行粘贴：每行都要真的执行（以前 cmd 下第二行会被拼到第一行尾部）。 */
func TestWinMultilinePaste(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("cmd 的多行语义")
	}
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-paste", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	out, err := s.SendTerm(context.Background(), info.ID,
		"for %i in (1 2) do @echo n=%i\necho second-line", 2000)
	if err != nil {
		t.Fatalf("多行: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	for _, want := range []string{"n=1", "n=2", "second-line"} {
		if !strings.Contains(r.Output, want) {
			t.Fatalf("输出缺 %q：%q", want, r.Output)
		}
	}
}

/* call 一个带 exit 的 .bat：shell 会退出，返回里要当场说清后果。 */
func TestWinCallBatExitHint(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("call .bat 是 cmd 的语义")
	}
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	dir := t.TempDir()
	bat := filepath.Join(dir, "build.bat")
	if err := os.WriteFile(bat, []byte("@echo building\r\n@exit 1\r\n"), 0o644); err != nil {
		t.Fatalf("写 build.bat: %v", err)
	}
	s := NewTerminalService(dir)
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-bat", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	out, err := s.SendTerm(context.Background(), info.ID, "call build.bat", 2000)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "building") {
		t.Fatalf("应看到脚本输出 building，得 %q", r.Output)
	}
	if !r.Exited {
		t.Fatalf("call 带 exit 的 .bat 应让 shell 退出，返回 exited=false（note=%q）", r.Note)
	}
	if !strings.Contains(r.Note, "shell") {
		t.Fatalf("退出时应在 note 里说清后果，得 note=%q", r.Note)
	}
}
