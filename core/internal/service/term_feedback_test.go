package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ezharness/core/internal/warp/sessionctx"
)

/*
send 的命令回显不能进 problems。

回显里常含 error/warning 字样（命令本身叫 ./check-errors.sh、或 grep 一个
错误日志），不清掉就会被当问题行误报——自测反馈里明确提到。
*/
func TestCookSentStripsEchoBeforeProblems(t *testing.T) {
	// 真实形态：提示符 + 命令回显，然后是真正的输出
	lines := []string{
		"xuanlv@mac ezharness % ./check-errors.sh --verbose",
		"项目: ezharness",
		"编译成功，0 errors",
	}
	// 未剥回显：回显里含 "errors" → 误报
	_, problems := cookOutput(lines)
	if len(problems) == 0 {
		t.Fatal("对照组：未剥回显时应能复现误报（说明测试没覆盖到）")
	}

	// 剥回显后：命令回显那行被去掉，剩下的不该误报
	cooked, problems := cookSent(lines, "./check-errors.sh --verbose")
	for _, l := range cooked {
		if strings.Contains(l, "./check-errors.sh") {
			t.Fatalf("命令回显未剥掉: %q", cooked)
		}
	}
	for _, p := range problems {
		if strings.Contains(p.Text, "./check-errors.sh") {
			t.Fatalf("命令回显被当成问题行: %+v", p)
		}
	}
	if len(cooked) != 2 || cooked[0] != "项目: ezharness" {
		t.Fatalf("剥回显后应只剩真输出: %q", cooked)
	}
}

/* 命令回显折行时也要能剥（去空白拼接后匹配）。 */
func TestCookSentStripsFoldedEcho(t *testing.T) {
	lines := []string{
		"user@host ~ % npm run build -- --project=very-long-name",
		"=another-arg",
		"build ok",
	}
	cooked, _ := cookSent(lines, "npm run build -- --project=very-long-name=another-arg")
	if len(cooked) != 1 || cooked[0] != "build ok" {
		t.Fatalf("折行回显应被整体剥掉: %q", cooked)
	}
}

/* 命令没回显（如交互输入）时不能误切。 */
func TestCookSentKeepsOutputWhenNoEcho(t *testing.T) {
	lines := []string{"hello", "world"}
	cooked, _ := cookSent(lines, "secret-password")
	if len(cooked) != 2 || cooked[0] != "hello" {
		t.Fatalf("没有回显时不该动输出: %q", cooked)
	}
}

/* 输出里含命令文本但不含回显时，不能把输出切断。 */
func TestCookSentDoesNotEatRealOutput(t *testing.T) {
	// 命令是 cat，输出内容里恰好有 "cat file.txt" 字样
	lines := []string{
		"cat file.txt", // 这才是回显（命令就叫这个）
		"log says: please cat file.txt again",
	}
	cooked, _ := cookSent(lines, "cat file.txt")
	if len(cooked) != 1 || !strings.Contains(cooked[0], "log says") {
		t.Fatalf("只应切掉回显那一行: %q", cooked)
	}
}

/*
有 run 任务在跑时 send 必须被拒。

以前会往 stdin 里排一条命令，和长任务抢输入：输出交错、退出码归属错乱。
*/
func TestSendRejectedWhileRunInFlight(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, _ := s.Create("t-send", "", "AI", 120, 30)
	sess, _ := s.Get(info.ID)
	waitIdleScreen(t, sess, 3*time.Second)
	ctx := sessionctx.WithIdentity(context.Background(), "sess-S", "会话 S")

	if _, err := s.RunTerm(ctx, info.ID, "sleep 3"); err != nil {
		t.Fatalf("run: %v", err)
	}
	_, err := s.SendTerm(ctx, info.ID, "echo interleaved")
	if err == nil {
		t.Fatal("run 在途时 send 应被拒")
	}
	if !strings.Contains(err.Error(), "在跑") {
		t.Fatalf("拒绝信息应说明原因: %v", err)
	}
}

/* read 的 from 是绝对行号（1 基、含），符合直觉；offset 仍是从末尾往回数。 */
func TestReadTermFromAbsoluteLine(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, _ := s.Create("t-from", "", "AI", 120, 30)
	sess, _ := s.Get(info.ID)
	waitIdleScreen(t, sess, 3*time.Second)

	jobOut, _ := s.RunTerm(context.Background(), info.ID, "seq 1 200")
	var jr termResult
	_ = json.Unmarshal([]byte(jobOut), &jr)
	if _, err := s.TermJobResult(context.Background(), info.ID, jr.Job, 10*time.Second, 0, 0); err != nil {
		t.Fatalf("result: %v", err)
	}

	// 从第 10 行开始读 5 行
	out, err := s.ReadTerm(context.Background(), info.ID, 5, 0, 10)
	if err != nil {
		t.Fatalf("read from: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(out), &r)
	if r.Range == "" || !strings.HasPrefix(r.Range, "10-14/") {
		t.Fatalf("from=10 + lines=5 应给出 10-14 段，得 range=%q", r.Range)
	}
	if !strings.Contains(r.Output, "10\n") && !strings.HasPrefix(r.Output, "10") {
		t.Fatalf("第 10 行应是 10: %q", r.Output)
	}

	// 末尾页（offset=0）与 from 定位互不干扰
	tail, _ := s.ReadTerm(context.Background(), info.ID, 5, 0, 0)
	var t2 termResult
	_ = json.Unmarshal([]byte(tail), &t2)
	if t2.Range == r.Range {
		t.Fatalf("末尾页与 from=10 不该是同一段: %q", t2.Range)
	}
}
