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

/* send 的静默等待:新输出停了就返回;一直被输出顶着就到上限返回 timedOut。 */
func TestWaitQuiet(t *testing.T) {
	sess := &TermSession{screen: newTermScreen(40, 4), condCh: make(chan struct{})}
	sess.lastOut = time.Now()

	go func() {
		time.Sleep(30 * time.Millisecond)
		sess.mu.Lock()
		sess.screen.write([]byte("hello\r\n"))
		sess.lastOut = time.Now()
		close(sess.condCh)
		sess.condCh = make(chan struct{})
		sess.mu.Unlock()
	}()
	exited, timedOut, _ := waitQuiet(context.Background(), sess, 40*time.Millisecond, 2*time.Second)
	if exited || timedOut {
		t.Fatalf("应等到静默返回, got exited=%v timedOut=%v", exited, timedOut)
	}
	if got := sess.screen.text(0, 0); !strings.Contains(got, "hello") {
		t.Fatalf("输出没收进屏幕: %q", got)
	}

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
				sess.mu.Lock()
				sess.screen.write([]byte("."))
				sess.lastOut = time.Now()
				close(sess.condCh)
				sess.condCh = make(chan struct{})
				sess.mu.Unlock()
			}
		}
	}()
	if _, timedOut2, _ := waitQuiet(context.Background(), sess, 60*time.Millisecond, 200*time.Millisecond); !timedOut2 {
		t.Fatal("持续输出应到上限返回 timedOut")
	}
}

/* send 取"这次命令改动的那几行":追加与原地改写都要落到这一段里。 */
func TestChangedSince(t *testing.T) {
	before := []string{"banner", "C:\\>", "", ""}
	after := []string{"banner", "C:\\>dir", "file-a", "file-b"}
	got := changedSince(before, after)
	if !strings.Contains(got, "dir") || !strings.Contains(got, "file-b") {
		t.Fatalf("漏了新内容: %q", got)
	}
	if strings.Contains(got, "banner") {
		t.Fatalf("把没变的行也算进来了: %q", got)
	}
	if got := changedSince(before, before); got != "" {
		t.Fatalf("无变化应返回空, got %q", got)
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
run/result 真实链路（真 PTY + 真 shell）：run 立即返回 running，result 取到
完成态、正确的退出码、以及该命令的输出。这是长任务走共享终端的核心。
*/
func TestTermRunAndResult(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-run", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	/* 等提示符就绪（zsh/bash 首屏要一点时间） */
	sess, _ := s.Get(info.ID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		idle := sess.gotOutput && time.Since(sess.lastOut) > 60*time.Millisecond
		sess.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	/* 快任务：run 后 result 一次拿到结果 */
	out, err := s.RunTerm(context.Background(), info.ID, "echo RUN_OK_$$; exit 7")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var r termResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("run result not json: %q", out)
	}
	if r.Job == "" || r.State != "running" {
		t.Fatalf("run 应立即返回 running 与 job id: %q", out)
	}
	res, err := s.TermJobResult(context.Background(), info.ID, r.Job, 5*time.Second, 0, 0)
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	r = termResult{}
	_ = json.Unmarshal([]byte(res), &r)
	if r.State != "done" || r.ExitCode == nil || *r.ExitCode != 7 {
		t.Fatalf("应完成且退出码 7: state=%s exit=%v note=%s", r.State, r.ExitCode, r.Note)
	}
	if !strings.Contains(r.Output, "RUN_OK_") {
		t.Fatalf("输出应包含命令结果，不含哨兵: %q", r.Output)
	}
	if strings.Contains(r.Output, "7777") || strings.Contains(r.Output, "printf") {
		t.Fatalf("哨兵与包装命令不得出现在输出里: %q", r.Output)
	}

	/* 慢任务：先 running（带进度尾部），等够后 done */
	out, _ = s.RunTerm(context.Background(), info.ID, "sleep 2; echo SLOW_DONE")
	_ = json.Unmarshal([]byte(out), &r)
	res, _ = s.TermJobResult(context.Background(), info.ID, r.Job, 0, 0, 0)
	mid := termResult{}
	_ = json.Unmarshal([]byte(res), &mid)
	if mid.State != "running" {
		t.Fatalf("慢任务立即查应为 running: %s", mid.State)
	}
	res, _ = s.TermJobResult(context.Background(), info.ID, r.Job, 6*time.Second, 0, 0)
	fin := termResult{}
	_ = json.Unmarshal([]byte(res), &fin)
	if fin.State != "done" || !strings.Contains(fin.Output, "SLOW_DONE") {
		t.Fatalf("等待后应完成并拿到输出: state=%s out=%q", fin.State, fin.Output)
	}

	/* 不存在的 job 给明确错误 */
	if _, err := s.TermJobResult(context.Background(), info.ID, "j999", 0, 0, 0); err == nil {
		t.Fatal("不存在的 job 应报错")
	}
}

/* 屏模型：run 的完成哨兵（OSC 7777）不上屏，只触发回调。 */
func TestScreenJobSentinel(t *testing.T) {
	sc := newTermScreen(80, 24)
	var gotJob string
	var gotCode int
	sc.onJobDone = func(job string, code int) {
		gotJob, gotCode = job, code
	}
	sc.write([]byte("before\n\x1b]7777;j3;5\x07after\r\n"))
	if gotJob != "j3" || gotCode != 5 {
		t.Fatalf("哨兵应触发回调 j3/5，得 %q/%d", gotJob, gotCode)
	}
	text := strings.Join(sc.visible(), "\n")
	if strings.Contains(text, "7777") {
		t.Fatalf("哨兵不得上屏: %q", text)
	}
	if !strings.Contains(text, "before") || !strings.Contains(text, "after") {
		t.Fatalf("前后正文应保留: %q", text)
	}
	/* ST 结尾的变体（ESC \）也要认 */
	gotJob = ""
	sc.write([]byte("\x1b]7777;j4;0\x1b\\"))
	if gotJob != "j4" || gotCode != 0 {
		t.Fatalf("ST 结尾的哨兵应触发回调 j4/0，得 %q/%d", gotJob, gotCode)
	}
	/* 别的 OSC（窗口标题）不触发 */
	gotJob = ""
	sc.write([]byte("\x1b]0;my title\x07"))
	if gotJob != "" {
		t.Fatalf("普通 OSC 不应触发回调: %q", gotJob)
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

	/* 会话 A 起一个在途任务：占用终端，清单里可见 */
	out, err := s.RunTerm(ctxA, info.ID, "sleep 1; echo job-done")
	if err != nil {
		t.Fatalf("A run: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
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

	/* 任务跑完后锁仍然在：一次调用结束不等于轮结束 */
	if _, err := s.TermJobResult(ctxA, info.ID, r.Job, 10*time.Second, 0, 0); err != nil {
		t.Fatalf("result: %v", err)
	}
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
	if _, err := s.RunTerm(context.Background(), info.ID, "echo x"); err == nil || !strings.Contains(err.Error(), "用户已接管") {
		t.Fatalf("接管后 run 应被拒: %v", err)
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
接管后 AI 的工具必须立刻返回，而不是等到超时：
result 正在 waitMs 里等、send 正在等静默——用户一点接管，两个都要马上拿到「已接管」。
建终端也直接锁上，不靠“等下一条命令才 claim”。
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

	/* result 在 waitMs 里等：接管后 500ms 内必须返回 errTakenOver */
	out, err = s.RunTerm(ctxA, nr.ID, "sleep 20")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)

	ret := make(chan error, 1)
	go func() {
		_, e := s.TermJobResult(ctxA, nr.ID, r.Job, 30*time.Second, 0, 0)
		ret <- e
	}()
	time.Sleep(300 * time.Millisecond)
	if err := s.TakeOverTerm(nr.ID); err != nil {
		t.Fatalf("takeover: %v", err)
	}
	select {
	case e := <-ret:
		if e == nil || !strings.Contains(e.Error(), "用户已接管") {
			t.Fatalf("result 应立即返回已接管，得到 %v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("接管后 result 还在等（应立刻返回）")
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

	if _, err := s.RunTerm(ctxA, info.ID, "sleep 5"); err != nil {
		t.Fatalf("run: %v", err)
	}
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

	/* A 在两个终端上各起一个在途任务 → 都被 A 占用 */
	outA, _ := s.RunTerm(ctxA, a.ID, "sleep 1")
	var jrA termResult
	_ = json.Unmarshal([]byte(outA), &jrA)
	_, _ = s.RunTerm(ctxA, b.ID, "sleep 1")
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
	/* 等 a 上的任务跑完，之后谁都能锁（有任务在途时 send 会被拒，是另一条规则） */
	if _, err := s.TermJobResult(context.Background(), a.ID, jrA.Job, 10*time.Second, 0, 0); err != nil {
		t.Fatalf("result: %v", err)
	}
	if _, err := s.SendTerm(context.Background(), a.ID, "echo free"); err != nil {
		t.Fatalf("释放且任务结束后应可被任意会话锁定: %v", err)
	}
}
