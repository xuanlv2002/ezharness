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
	sess := &TermSession{ID: "t1", ring: newRing(16)}
	s.sessions["t1"] = sess

	s.remove(sess)
	if _, ok := s.sessions["t1"]; ok {
		t.Fatal("t1 应被移除")
	}
	if _, err := s.Get("t1"); err == nil {
		t.Fatal("移除后 Get 应报错")
	}
}

// zsh 共享终端首屏不带 PROMPT_SP 标记行（反白 % + 一屏空格）：标记按创建时的
// 列宽打印，观看端随后缩窄就露出来，表现为终端多一行 %。起真实 zsh 回放验证。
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

	screen := newTermScreen(120, 30)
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
			screen.write(c.data)
			for _, line := range screen.visible() {
				// 提示符行以 % 结尾：首屏就绪
				if strings.HasSuffix(strings.TrimSpace(line), "%") {
					gotPrompt = true
				}
			}
		case <-time.After(2500 * time.Millisecond):
		}
	}
	lines := screen.visible()
	if !gotPrompt {
		t.Skipf("2500ms 内没见到提示符（用户 rc 加载慢），首屏: %q", lines)
	}
	/* PROMPT_SP 标记行的形态：整行只有 "%" + 大量空格。参数生效时不存在这样的行。 */
	for _, line := range lines {
		if strings.HasPrefix(line, "% ") || line == "%" {
			t.Fatalf("首屏残留 PROMPT_SP 标记行: %q（全屏 %q）", line, lines)
		}
	}
}

/*
send 真实链路（真 PTY + 真 shell）：短命令一次拿到输出与退出码，且哨兵不上屏、
包装命令不外泄。这是共享终端干活的核心路径。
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

	/* 退出码用子 shell 造：直接 `exit 7` 会真的把会话退掉（真终端就是这样） */
	out, err := s.SendTerm(context.Background(), info.ID, `echo SEND_OK_$$; sh -c "exit 7"`)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	var r termResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("send result not json: %q", out)
	}
	if r.ExitCode == nil || *r.ExitCode != 7 {
		t.Fatalf("应给出退出码 7: exit=%v note=%s", r.ExitCode, r.Note)
	}
	if !strings.Contains(r.Output, "SEND_OK_") {
		t.Fatalf("输出应包含命令结果: %q", r.Output)
	}
	for _, leak := range []string{"7777", "__ez", "printf"} {
		if strings.Contains(r.Output, leak) {
			t.Fatalf("包装与哨兵不得出现在输出里（%q）: %q", leak, r.Output)
		}
	}

	/* 后台起的进程：send 到 10 秒上限先返回「还在跑」，不给退出码；read 能看输出 */
	start := time.Now()
	out, err = s.SendTerm(context.Background(), info.ID, "sleep 20 & echo STARTED")
	if err != nil {
		t.Fatalf("send slow: %v", err)
	}
	if time.Since(start) > 12*time.Second {
		t.Fatalf("长命令应在上限附近返回，实际等了 %v", time.Since(start))
	}
	_ = json.Unmarshal([]byte(out), &r)
	tail, err := s.ReadTerm(context.Background(), info.ID, 20, 0, 0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(tail, "STARTED") {
		t.Fatalf("read 应看到命令输出: %q", tail)
	}
}

/* 屏模型：send 的完成哨兵（OSC 7777）不上屏，只触发回调。 */
func TestScreenJobSentinel(t *testing.T) {
	sc := newTermScreen(80, 24)
	var gotToken string
	var gotCode int
	sc.onSentinel = func(token string, code int) {
		gotToken, gotCode = token, code
	}
	sc.write([]byte("before\n\x1b]7777;ab12;5\x07after\r\n"))
	if gotToken != "ab12" || gotCode != 5 {
		t.Fatalf("哨兵应触发回调 ab12/5，得 %q/%d", gotToken, gotCode)
	}
	text := strings.Join(sc.visible(), "\n")
	if strings.Contains(text, "7777") {
		t.Fatalf("哨兵不得上屏: %q", text)
	}
	if !strings.Contains(text, "before") || !strings.Contains(text, "after") {
		t.Fatalf("前后正文应保留: %q", text)
	}
	/* ST 结尾的变体（ESC \）也要认 */
	gotToken = ""
	sc.write([]byte("\x1b]7777;cd34;0\x1b\\"))
	if gotToken != "cd34" || gotCode != 0 {
		t.Fatalf("ST 结尾的哨兵应触发回调 cd34/0，得 %q/%d", gotToken, gotCode)
	}
	/* 别的 OSC（窗口标题）不触发 */
	gotToken = ""
	sc.write([]byte("\x1b]0;my title\x07"))
	if gotToken != "" {
		t.Fatalf("普通 OSC 不应触发回调: %q", gotToken)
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

	/* 会话 A 发一条还要跑一会的命令：占用终端，清单里可见 */
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)
	go func() { _, _ = s.SendTerm(ctxA, info.ID, "sleep 1; echo job-done") }()
	time.Sleep(200 * time.Millisecond)
	if list := s.List(); list[0].Owner != "会话 A" || !list[0].AIbusy {
		t.Fatalf("在途任务应占用: %+v", list)
	}

	/* 会话 B 来操作：被拒，并告知占用者 */
	if _, err := s.SendTerm(ctxB, info.ID, "echo from-b"); err == nil || !strings.Contains(err.Error(), "会话 A") {
		t.Fatalf("B 应被拒并告知占用者: %v", err)
	}
	/* 用户手敲：AI 持有期间同样被锁 */
	if err := s.UserInput(info.ID, []byte("echo user\r")); err == nil || !strings.Contains(err.Error(), "输入已锁定") {
		t.Fatalf("AI 持有时用户输入应被拒: %v", err)
	}

	/* 命令跑完后锁仍然在：一次调用结束不等于轮结束 */
	time.Sleep(1200 * time.Millisecond)
	if list := s.List(); list[0].Owner != "会话 A" || !list[0].AIbusy {
		t.Fatalf("任务结束后占用应保持到轮结束: %+v", list)
	}

	/* 用户接管：AI 的写操作一律被拒，占用清除（在跑的命令不受影响） */
	if err := s.TakeOverTerm(info.ID); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if list := s.List(); len(list) != 1 || !list[0].TakenOver || list[0].AIbusy {
		t.Fatalf("接管后清单应反映 takenOver 且不忙: %+v", list)
	}
	if _, err := s.SendTerm(context.Background(), info.ID, "echo x"); err == nil || !strings.Contains(err.Error(), "用户已接管") {
		t.Fatalf("接管后 send 应被拒: %v", err)
	}
	/* 接管后用户能敲 */
	if err := s.UserInput(info.ID, []byte("echo user-ok\r")); err != nil {
		t.Fatalf("接管后用户输入应可用: %v", err)
	}

	/* 用户释放：回到无主，会话 A 可以重新锁上 */
	if err := s.ReleaseTerm(info.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if list := s.List(); list[0].TakenOver || list[0].AIbusy {
		t.Fatalf("释放后应回到无主: %+v", list)
	}
	if _, err := s.SendTerm(ctxA, info.ID, "echo again"); err != nil {
		t.Fatalf("释放后应可被 AI 重新锁定: %v", err)
	}

	/* 轮结束：会话 A 的占用释放，谁的输入都放行 */
	s.ReleaseOwner(context.Background(), "sess-A")
	if list := s.List(); list[0].Owner != "" || list[0].AIbusy {
		t.Fatalf("轮结束后占用应释放: %+v", list)
	}
	if err := s.UserInput(info.ID, []byte("echo free\r")); err != nil {
		t.Fatalf("轮结束后用户输入应可用: %v", err)
	}
}

/*
接管后 AI 的工具必须立刻返回，而不是等到超时：send 正在等命令跑完，
用户一点接管就要马上拿到「已接管」。建终端也直接锁上，不靠“等下一条命令才 claim”。
*/
func TestTermTakeOverReturnsImmediately(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)

	/* new 即锁（身份由 warp 注入 ctx，这里直接带上） */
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

	/* send 在等一条 20 秒的命令：接管后 2 秒内必须返回 errTakenOver */
	waitIdleScreen(t, mustSess(t, s, nr.ID), 3*time.Second)
	ret := make(chan error, 1)
	go func() {
		_, e := s.SendTerm(ctxA, nr.ID, "sleep 20")
		ret <- e
	}()
	time.Sleep(300 * time.Millisecond)
	if err := s.TakeOverTerm(nr.ID); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	select {
	case e := <-ret:
		if e == nil || !strings.Contains(e.Error(), "用户已接管") {
			t.Fatalf("send 应立即返回已接管，得到 %v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("接管后 send 还在等（应立刻返回）")
	}

	/* read 也直接拒 */
	if _, err := s.ReadTerm(context.Background(), nr.ID, 0, 0, 0); err == nil || !strings.Contains(err.Error(), "用户已接管") {
		t.Fatalf("接管后 read 应被拒: %v", err)
	}
}

/*
后台 run 任务在跑不算持有：轮结束（含用户点停止）后终端应真的可以操作。
曾把 runningJobs 算进锁，导致后台 long-running 命令没跑完时状态一直是
「AI 操作中」——用户接管再释放看似无效。
*/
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
	go func() { _, _ = s.SendTerm(ctxA, info.ID, "sleep 5") }()
	time.Sleep(200 * time.Millisecond)
	if list := s.List(); !list[0].AIbusy {
		t.Fatalf("轮内应算持有: %+v", list)
	}

	/* 轮结束（用户停轮/轮正常收尾）：后台命令还在跑，但锁必须释放 */
	s.ReleaseOwner(context.Background(), "sess-A")
	if list := s.List(); list[0].AIbusy || list[0].Owner != "" {
		t.Fatalf("后台任务在跑不算持有: %+v", list)
	}
	if err := s.UserInput(info.ID, []byte("echo ok\r")); err != nil {
		t.Fatalf("释放后用户输入应可用: %v", err)
	}

	/* 接管后再释放：也不能因为后台任务在跑翻回 AI 操作中 */
	if err := s.TakeOverTerm(info.ID); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if err := s.ReleaseTerm(info.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if list := s.List(); list[0].AIbusy || list[0].TakenOver {
		t.Fatalf("释放后应是无主: %+v", list)
	}
}

/*
轮结束释放：会话这一轮占用的终端全部回到无主；用户已接管的保持接管
（轮结束不能替用户交还）。
*/
func TestTermReleaseOwnerOnTurnEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	a, _ := s.Create("t-a", "", "AI", 120, 30)
	b, _ := s.Create("t-b", "", "AI", 120, 30)
	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 A")

	/* A 在两个终端上各发一条还要跑一会的命令 → 都被 A 占用 */
	waitIdleScreen(t, mustSess(t, s, a.ID), 3*time.Second)
	waitIdleScreen(t, mustSess(t, s, b.ID), 3*time.Second)
	go func() { _, _ = s.SendTerm(ctxA, a.ID, "sleep 2") }()
	time.Sleep(150 * time.Millisecond)
	go func() { _, _ = s.SendTerm(ctxA, b.ID, "sleep 2") }()
	time.Sleep(150 * time.Millisecond)
	/* 用户接管第二个：这是用户的决定 */
	_ = s.TakeOverTerm(b.ID)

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
	/* 等 a 上的命令跑完，之后谁都能锁（有命令在途时第二条 send 会被拒，是另一条规则） */
	time.Sleep(2500 * time.Millisecond)
	if _, err := s.SendTerm(context.Background(), a.ID, "echo free"); err != nil {
		t.Fatalf("释放且任务结束后应可被任意会话锁定: %v", err)
	}
}

/*
send 必须像真终端一样：cd / export 跨命令有效（描述里承诺了「cd/环境变量跨命令有效」），
^C 原样发中断而不是被拼成一行 shell 命令。
*/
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

	/* cd 跨命令：曾因为给命令套了子 shell 而失效 */
	if _, err := s.SendTerm(context.Background(), info.ID, "cd /tmp"); err != nil {
		t.Fatalf("cd: %v", err)
	}
	out, err := s.SendTerm(context.Background(), info.ID, "pwd")
	if err != nil {
		t.Fatalf("pwd: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "/tmp") {
		t.Fatalf("cd 应跨命令有效，pwd 得 %q", r.Output)
	}

	/* export 跨命令 */
	if _, err := s.SendTerm(context.Background(), info.ID, "export EZ_T=hello"); err != nil {
		t.Fatalf("export: %v", err)
	}
	out, err = s.SendTerm(context.Background(), info.ID, "echo \"T=$EZ_T\"")
	if err != nil {
		t.Fatalf("echo env: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &r)
	if !strings.Contains(r.Output, "T=hello") {
		t.Fatalf("export 应跨命令有效，得 %q", r.Output)
	}

	/* ^C：原样发，不能把哨兵那行敲到提示符上 */
	out, err = s.SendTerm(context.Background(), info.ID, "sleep 30")
	if err != nil {
		t.Fatalf("sleep: %v", err)
	}
	if _, err := s.SendTerm(context.Background(), info.ID, `\u0003`); err != nil {
		t.Fatalf("ctrl-c: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	tail, err := s.ReadTerm(context.Background(), info.ID, 10, 0, 0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(tail, "__ez") || strings.Contains(tail, "7777;") {
		t.Fatalf("^C 之后哨兵包装不得出现在终端上: %q", tail)
	}
}

/*
shell 退出后终端会话直接收掉：留一个发不了命令的标签只会让人以为它还能用。
正在等的 send 仍能拿到「shell 已退出」（不是「终端不存在」）。
*/
func TestShellExitClosesTerminal(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-exit2", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	/* 裸 exit 现在跑在子进程里：拿到退出码 0，终端本身不能消失 */
	out, err := s.SendTerm(context.Background(), info.ID, "exit 0")
	if err != nil {
		t.Fatalf("send exit 不该报错（已在子进程里跑）: %v", err)
	}
	var rr termResult
	_ = json.Unmarshal([]byte(out), &rr)
	if rr.ExitCode == nil || *rr.ExitCode != 0 {
		t.Fatalf("exit 0 的退出码应为 0: %+v", rr.ExitCode)
	}
	if _, err := s.Get(info.ID); err != nil {
		t.Fatalf("exit 之后终端应还在: %v", err)
	}
	if out, err := s.SendTerm(context.Background(), info.ID, "echo alive"); err != nil || !strings.Contains(out, "alive") {
		t.Fatalf("exit 之后终端应仍可执行命令: %v %s", err, out)
	}

	/* 真把交互 shell 弄死（命令在子进程里跑，$$ 是子进程；$PPID 才是终端
	   的交互 shell）：仍得报「shell 已退出」而不是留一个死标签 */
	_, err = s.SendTerm(context.Background(), info.ID, "kill -9 $PPID")
	if err == nil || !strings.Contains(err.Error(), "shell 已退出") {
		t.Fatalf("send 应报 shell 已退出，得到 %v", err)
	}

	/* 会话从清单消失 */
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(s.List()) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := s.List(); len(got) != 0 {
		t.Fatalf("shell 退出后终端应被收掉，清单仍有 %+v", got)
	}
	if _, err := s.Get(info.ID); err == nil {
		t.Fatal("已收掉的终端再取应报不存在")
	}
}
