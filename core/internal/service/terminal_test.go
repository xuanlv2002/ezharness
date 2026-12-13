package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	pty "github.com/aymanbagabas/go-pty"

	"ezharness/core/internal/warp/sessionctx"
)

func TestRingBuffer(t *testing.T) {
	r := newRing(8)
	r.append([]byte("12345"))
	if got := string(r.snapshot()); got != "12345" {
		t.Fatalf("snapshot = %q", got)
	}
	r.append([]byte("678"))
	if got := string(r.snapshot()); got != "12345678" {
		t.Fatalf("append snapshot = %q", got)
	}
	r.append([]byte("90abcdef")) // 覆盖最旧,保留流式最新 8 字节
	if got := string(r.snapshot()); got != "90abcdef" {
		t.Fatalf("overflow snapshot = %q", got)
	}
}

func TestIsRawControl(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"\u0003", true},       // 纯 ^C
		{"\u0003\u0003", true}, // 多个控制符
		{"y\r", false},         // 含可打印内容
		{"echo hi", false},     // 普通命令
		{"", false},            // 空
		{"\ty", false},         // \t 不算控制输入
	}
	for _, c := range cases {
		if got := isRawControl(c.in); got != c.want {
			t.Errorf("isRawControl(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

/* 终端全局共享:Get 按 id 取,id 必填(没有"最近使用"兜底)。 */
func TestGetRequiresID(t *testing.T) {
	s := NewTerminalService("")
	s.sessions["t1"] = &TermSession{ID: "t1", Name: "build"}

	if _, err := s.Get("t1"); err != nil {
		t.Fatalf("按 id 访问应成功: %v", err)
	}
	if _, err := s.Get(""); err == nil {
		t.Fatal("省略 id 应报错(不再兜底到最近终端)")
	}
	if _, err := s.Get("t9"); err == nil {
		t.Fatal("不存在的终端应报错")
	}
}

/* remove 摘除会话并广播清单。 */
func TestRemoveDropsSession(t *testing.T) {
	s := NewTerminalService("")
	sess := &TermSession{ID: "t1", ring: newRing(16), log: newTermLog(10)}
	s.sessions["t1"] = sess

	s.remove(sess)
	if _, ok := s.sessions["t1"]; ok {
		t.Fatal("t1 应被移除")
	}
	if _, err := s.Get("t1"); err == nil {
		t.Fatal("移除后 Get 应报错")
	}
}

// zsh 共享终端首屏不带 PROMPT_SP 标记行（反白 % + 一屏空格）。
func TestTermZshNoPromptSp(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	if runtime.GOOS == "windows" {
		t.Skip("zsh PROMPT_SP 是 mac/Linux 行为")
	}
	sh, args := shellCommand()
	if filepath.Base(sh) != "zsh" {
		t.Skip("当前 SHELL 不是 zsh")
	}
	p, err := pty.New()
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	defer p.Close()
	_ = p.Resize(120, 30)
	cmd := p.Command(sh, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PS1=%m%# ")
	if err := cmd.Start(); err != nil {
		t.Skipf("start zsh: %v", err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()

	log := newTermLog(200)
	type chunk struct {
		data []byte
		err  error
	}
	ch := make(chan chunk, 32)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			if n > 0 {
				ch <- chunk{data: append([]byte(nil), buf[:n]...)}
			}
			if err != nil {
				ch <- chunk{err: err}
				return
			}
		}
	}()
	deadline := time.Now().Add(2500 * time.Millisecond)
	gotPrompt := false
	for time.Now().Before(deadline) && !gotPrompt {
		select {
		case c := <-ch:
			if c.err != nil {
				t.Skipf("zsh 提前退出: %v", c.err)
			}
			log.write(c.data)
			for _, line := range log.all() {
				if strings.HasSuffix(strings.TrimSpace(line), "%") {
					gotPrompt = true
				}
			}
		case <-time.After(2500 * time.Millisecond):
		}
	}
	lines := log.all()
	if !gotPrompt {
		t.Skipf("2500ms 内没见到提示符（用户 rc 加载慢），首屏: %q", lines)
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "% ") || line == "%" {
			t.Fatalf("首屏残留 PROMPT_SP 标记行: %q（全屏 %q）", line, lines)
		}
	}
}

/*
send 的真实链路（真 PTY + 真 shell）：原样写入、短命令快速返回、输出里只有
命令自己的东西——没有任何包装行或哨兵。
*/
func TestSendRunThrough(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-send", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	start := time.Now()
	out, err := s.SendTerm(context.Background(), info.ID, "echo SEND_OK_123", 1000)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if el := time.Since(start); el > 900*time.Millisecond {
		t.Fatalf("短命令应在静默 150ms 后立刻返回，实际 %v", el)
	}
	var r termResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("send result not json: %q", out)
	}
	if !strings.Contains(r.Output, "SEND_OK_123") {
		t.Fatalf("输出应包含命令结果: %q", r.Output)
	}
	for _, leak := range []string{"7777", "__ez", "printf", "${SHELL}"} {
		if strings.Contains(r.Output, leak) {
			t.Fatalf("输出里不得有包装痕迹（%q）: %q", leak, r.Output)
		}
	}
}

/*
交互程序可用：python REPL 里发表达式要拿到值，不是 SyntaxError。
这是旧实现（往 stdin 注入哨兵）彻底失效的场景。
*/
func TestSendInteractiveRepl(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("没有 python3")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-repl", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	if _, err := s.SendTerm(context.Background(), info.ID, "python3 -q", 1500); err != nil {
		t.Fatalf("启动 python: %v", err)
	}
	out, err := s.SendTerm(context.Background(), info.ID, "print(6*7)", 2000)
	if err != nil {
		t.Fatalf("send 表达式: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "42") {
		t.Fatalf("REPL 应返回 42: %q", r.Output)
	}
	if strings.Contains(r.Output, "SyntaxError") {
		t.Fatalf("不该出现 SyntaxError（说明还有东西被注入 stdin）: %q", r.Output)
	}
	_, _ = s.SendTerm(context.Background(), info.ID, `\u0004`, 500) // Ctrl-D 退出 REPL
}

/* 长命令：waitMs 到点就返回已产出部分，之后 read 接着看。 */
func TestSendLongRunningReturnsAtDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-slow", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	start := time.Now()
	out, err := s.SendTerm(context.Background(), info.ID,
		chainCmd("echo STARTED", sleepCmd(5), "echo DONE"), 800)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if el := time.Since(start); el > 2500*time.Millisecond {
		t.Fatalf("应在 waitMs 附近返回，实际 %v", el)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "STARTED") {
		t.Fatalf("应回传已产出的输出: %q", r.Output)
	}
	if strings.Contains(r.Output, "DONE") {
		t.Fatalf("还没跑完不该有 DONE: %q", r.Output)
	}
	time.Sleep(5 * time.Second)
	tail, err := s.ReadTerm(context.Background(), info.ID, 30, 0, 0, 0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(tail, "DONE") {
		t.Fatalf("read 应看到后续输出: %q", tail)
	}
}

/* ^C 之后 shell 仍可用。 */
func TestSendCtrlCKeepsShell(t *testing.T) {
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

	if _, err := s.SendTerm(context.Background(), info.ID, sleepCmd(30), 300); err != nil {
		t.Fatalf("sleep: %v", err)
	}
	if _, err := s.SendTerm(context.Background(), info.ID, `\u0003`, 300); err != nil {
		t.Fatalf("ctrl-c: %v", err)
	}
	out, err := s.SendTerm(context.Background(), info.ID, "echo alive-after-ctrlc", 1000)
	if err != nil {
		t.Fatalf("shell 应仍可用: %v", err)
	}
	if !strings.Contains(out, "alive-after-ctrlc") {
		t.Fatalf("^C 后命令应能执行: %q", out)
	}
}

/*
shell 退出（含 source 一个末尾 exit 1 的脚本）时**标签保留**：历史仍可读，
下一次 send 自动重启 shell 并继续干活。
*/
func TestShellExitKeepsTerminal(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	dir := t.TempDir()
	scriptCmd := exitScript(t, dir)
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-exit", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	if _, err := s.SendTerm(context.Background(), info.ID, scriptCmd, 1500); err != nil {
		t.Fatalf("source/call: %v", err)
	}
	/* 会话还在 */
	if _, err := s.Get(info.ID); err != nil {
		t.Fatalf("shell 退出后标签应保留: %v", err)
	}
	hist, err := s.ReadTerm(context.Background(), info.ID, 50, 0, 0, 0)
	if err != nil {
		t.Fatalf("历史应可读: %v", err)
	}
	if !strings.Contains(hist, "building") {
		t.Fatalf("历史里应有退出前的输出: %q", hist)
	}

	/* 下一次 send 自动重启 */
	out, err := s.SendTerm(context.Background(), info.ID, "echo after-restart", 2000)
	if err != nil {
		t.Fatalf("应能自动重启: %v", err)
	}
	if !strings.Contains(out, "after-restart") {
		t.Fatalf("重启后应能执行命令: %q", out)
	}
}

/*
终端的 AI 占用与用户接管：一次调用结束锁不释放（保持到轮结束）；别的会话
此时被拒并告知占用者；持有期间用户输入被锁；用户接管后 AI 的写操作一律被拒，
交还后回到无主。与浏览器标签同款语义。
*/
func TestTermTakeOverAndOwnerLock(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-lock", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 A")
	ctxB := sessionctx.WithIdentity(context.Background(), "sess-B", "会话 B")

	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)
	go func() { _, _ = s.SendTerm(ctxA, info.ID, "echo job-done", 2000) }()
	time.Sleep(100 * time.Millisecond)
	if list := s.List(); list[0].Owner != "会话 A" || !list[0].AIbusy {
		t.Fatalf("在途任务应占用: %+v", list)
	}

	if _, err := s.SendTerm(ctxB, info.ID, "echo from-b", 1000); err == nil || !strings.Contains(err.Error(), "会话 A") {
		t.Fatalf("B 应被拒并告知占用者: %v", err)
	}
	if err := s.UserInput(info.ID, []byte("echo user\r")); err == nil || !strings.Contains(err.Error(), "输入已锁定") {
		t.Fatalf("AI 持有时用户输入应被拒: %v", err)
	}

	time.Sleep(1500 * time.Millisecond)
	if list := s.List(); list[0].Owner != "会话 A" || !list[0].AIbusy {
		t.Fatalf("任务结束后占用应保持到轮结束: %+v", list)
	}

	if err := s.TakeOverTerm(info.ID); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if list := s.List(); len(list) != 1 || !list[0].TakenOver || list[0].AIbusy {
		t.Fatalf("接管后清单应反映 takenOver 且不忙: %+v", list)
	}
	if _, err := s.SendTerm(context.Background(), info.ID, "echo x", 500); err == nil || !strings.Contains(err.Error(), "用户已接管") {
		t.Fatalf("接管后 send 应被拒: %v", err)
	}
	if err := s.UserInput(info.ID, []byte("echo user-ok\r")); err != nil {
		t.Fatalf("接管后用户输入应可用: %v", err)
	}

	if err := s.ReleaseTerm(info.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if list := s.List(); list[0].TakenOver || list[0].AIbusy {
		t.Fatalf("释放后应回到无主: %+v", list)
	}
	if _, err := s.SendTerm(ctxA, info.ID, "echo again", 1000); err != nil {
		t.Fatalf("释放后应可被 AI 重新锁定: %v", err)
	}

	s.ReleaseOwner(context.Background(), "sess-A")
	if list := s.List(); list[0].Owner != "" || list[0].AIbusy {
		t.Fatalf("轮结束后占用应释放: %+v", list)
	}
	if err := s.UserInput(info.ID, []byte("echo free\r")); err != nil {
		t.Fatalf("轮结束后用户输入应可用: %v", err)
	}
}

/* 接管后 AI 的工具立刻返回，不等 waitMs 耗完。 */
func TestTermTakeOverReturnsImmediately(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)

	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 A")
	out, err := s.NewTerm(ctxA, "t-new", "")
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	var nr termResult
	_ = json.Unmarshal([]byte(out), &nr)
	if list := s.List(); !list[0].AIbusy {
		t.Fatalf("新建即应持有: %+v", list)
	}

	waitIdleScreen(t, mustSess(t, s, nr.ID), 3*time.Second)
	ret := make(chan error, 1)
	go func() {
		// 持续输出 + 长 waitMs：正常情况下会一直占着，接管必须立刻打断
		_, e := s.SendTerm(ctxA, nr.ID, loopEchoCmd(), 10000)
		ret <- e
	}()
	time.Sleep(400 * time.Millisecond)
	if err := s.TakeOverTerm(nr.ID); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	select {
	case e := <-ret:
		if e != nil && !strings.Contains(e.Error(), "用户已接管") {
			t.Fatalf("send 应返回已接管（或无错），得到 %v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("接管后 send 还在等（应立刻返回）")
	}
	_, _ = s.SendTerm(context.Background(), nr.ID, `\u0003`, 0)

	/* read 是只读的：接管期间照常可用（用户敲了半天想让 AI 看看发生了什么，
	   读也不行就太别扭了）；只有 send 这种会抢输入的才拦 */
	if out, err := s.ReadTerm(context.Background(), nr.ID, 20, 0, 0, 0); err != nil {
		t.Fatalf("接管后 read 应仍可用: %v", err)
	} else if strings.Contains(out, "用户已接管") {
		t.Fatalf("read 不该返回拒绝信息: %q", out)
	}
	/* send 仍然被拒 */
	if _, err := s.SendTerm(context.Background(), nr.ID, "echo x", 500); err == nil || !strings.Contains(err.Error(), "用户已接管") {
		t.Fatalf("接管后 send 应被拒: %v", err)
	}
}

/* 轮结束（含用户停轮）：后台命令还在跑也不算持有。 */
func TestTermRunningJobNotLock(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-bg", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 A")

	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)
	go func() { _, _ = s.SendTerm(ctxA, info.ID, sleepCmd(5), 400) }()
	time.Sleep(100 * time.Millisecond)
	if list := s.List(); !list[0].AIbusy {
		t.Fatalf("轮内应算持有: %+v", list)
	}

	s.ReleaseOwner(context.Background(), "sess-A")
	if list := s.List(); list[0].AIbusy || list[0].Owner != "" {
		t.Fatalf("后台任务在跑不算持有: %+v", list)
	}
	if err := s.UserInput(info.ID, []byte("echo ok\r")); err != nil {
		t.Fatalf("释放后用户输入应可用: %v", err)
	}
	_, _ = s.SendTerm(context.Background(), info.ID, `\u0003`, 0)
}

/* 轮结束释放：会话这一轮占用的终端全部回到无主；用户已接管的保持接管。 */
func TestTermReleaseOwnerOnTurnEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	a, _ := s.Create("t-a", "", "AI", 120, 30)
	b, _ := s.Create("t-b", "", "AI", 120, 30)
	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 A")

	waitIdleScreen(t, mustSess(t, s, a.ID), 3*time.Second)
	waitIdleScreen(t, mustSess(t, s, b.ID), 3*time.Second)
	go func() { _, _ = s.SendTerm(ctxA, a.ID, "echo a", 1500) }()
	time.Sleep(100 * time.Millisecond)
	go func() { _, _ = s.SendTerm(ctxA, b.ID, "echo b", 1500) }()
	time.Sleep(100 * time.Millisecond)

	_ = s.TakeOverTerm(b.ID) // 用户接管第二个：这是用户的决定

	s.ReleaseOwner(context.Background(), "sess-A")

	byID := map[string]TermInfo{}
	for _, it := range s.List() {
		byID[it.ID] = it
	}
	if byID[a.ID].Owner != "" {
		t.Fatalf("轮结束后 A 的占用应释放: %+v", byID[a.ID])
	}
	if !byID[b.ID].TakenOver {
		t.Fatalf("用户接管的终端不能被轮结束改掉: %+v", byID[b.ID])
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := s.SendTerm(context.Background(), a.ID, "echo free", 1000); err != nil {
		t.Fatalf("释放后应可被任意会话锁定: %v", err)
	}
}

/* cd / export 跨命令有效：send 就是打字，shell 状态自然保留。 */
func TestSendKeepsSessionState(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-sess", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	tmpDir := os.TempDir()
	if _, err := s.SendTerm(context.Background(), info.ID, "cd "+tmpDir, 500); err != nil {
		t.Fatalf("cd: %v", err)
	}
	out, err := s.SendTerm(context.Background(), info.ID, pwdCmd(), 800)
	if err != nil {
		t.Fatalf("pwd: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(strings.ToLower(r.Output), strings.ToLower(tmpDir)) {
		t.Fatalf("cd 应跨命令有效，pwd 得 %q（期望 %q）", r.Output, tmpDir)
	}

	setCmd := `export EZ_T=hello`
	readCmd := `echo "T=$EZ_T"`
	if isWin() {
		setCmd = `set EZ_T=hello`
		readCmd = `echo T=%EZ_T%`
	}
	if _, err := s.SendTerm(context.Background(), info.ID, setCmd, 500); err != nil {
		t.Fatalf("export/set: %v", err)
	}
	out, err = s.SendTerm(context.Background(), info.ID, readCmd, 800)
	if err != nil {
		t.Fatalf("echo env: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "T=hello") {
		t.Fatalf("export 应跨命令有效，得 %q", r.Output)
	}
}

/* 多行粘贴（heredoc）也要能用：send 按行补 \r，每行都真的提交。 */
func TestSendMultilinePaste(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-multi", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	out, err := s.SendTerm(context.Background(), info.ID, "echo a\n"+forLoopCmd(), 1500)
	if err != nil {
		t.Fatalf("多行: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	for _, want := range []string{"a", "n=1", "n=2"} {
		if !strings.Contains(r.Output, want) {
			t.Fatalf("输出缺 %q：%q", want, r.Output)
		}
	}
}
