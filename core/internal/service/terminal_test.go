package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	pty "github.com/aymanbagabas/go-pty"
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
	exited, timedOut := waitQuiet(context.Background(), sess, 40*time.Millisecond, 2*time.Second)
	if exited || timedOut {
		t.Fatalf("应等到静默返回, got exited=%v timedOut=%v", exited, timedOut)
	}
	if got := sess.screen.text(0); !strings.Contains(got, "hello") {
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
	if _, timedOut2 := waitQuiet(context.Background(), sess, 60*time.Millisecond, 200*time.Millisecond); !timedOut2 {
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
