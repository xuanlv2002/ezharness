package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

/*
Agent 实际拿到的东西：真 PTY 跑一条「构建失败」的命令，检查 result 的
output 是不是干净、可读、错误可见。

这是终端可用性的核心判据——不是「能拿到字」，而是「拿到的字直接能懂」。
以前同一条命令给模型的是：命令回显（折行成 3-4 行、夹着哨兵转义）、5 行
重复警告、错误埋在中间、最后一行提示符，共十几行噪声。
*/
func TestTermResultAgentReadable(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-read", "", "AI", 100, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	sess, _ := s.Get(info.ID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		idle := sess.gotOutput && time.Since(sess.lastOut) > 80*time.Millisecond
		sess.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	cmd := `for i in 1 2 3 4 5; do echo "warn: deprecated API used"; done; ` +
		`echo "src/app.ts:42:10 - error TS2304: Cannot find name 'foo'"; ` +
		`echo "0 errors, 0 warnings"; exit 1`
	out, err := s.RunTerm(context.Background(), info.ID, cmd)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var jr termResult
	if err := json.Unmarshal([]byte(out), &jr); err != nil {
		t.Fatalf("run json: %v", err)
	}
	res, err := s.TermJobResult(context.Background(), info.ID, jr.Job, 10*time.Second, 0, 0)
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	var r termResult
	if err := json.Unmarshal([]byte(res), &r); err != nil {
		t.Fatalf("result json: %v", err)
	}

	if r.State != "done" || r.ExitCode == nil || *r.ExitCode != 1 {
		t.Fatalf("应完成且退出码 1: state=%s exit=%v", r.State, r.ExitCode)
	}
	// 命令回显与哨兵不能出现在输出里
	for _, leak := range []string{"__ez", "7777;"} {
		if strings.Contains(r.Output, leak) {
			t.Errorf("回显泄漏到输出: %q\n%s", leak, r.Output)
		}
	}
	// 提示符不能出现在输出里
	if strings.Contains(r.Output, "@") && strings.HasSuffix(strings.TrimSpace(r.Output), "%") {
		t.Errorf("提示符残留: %q", r.Output)
	}
	// 真正的错误必须在
	if !strings.Contains(r.Output, "error TS2304") {
		t.Errorf("错误行丢失:\n%s", r.Output)
	}
	// 5 行相同警告折叠成 1 行 + 说明
	if n := strings.Count(r.Output, "warn: deprecated API used"); n != 1 {
		t.Errorf("重复警告应折叠成 1 行，得 %d 行:\n%s", n, r.Output)
	}
	if !strings.Contains(r.Output, "已折叠") {
		t.Errorf("缺少折叠说明:\n%s", r.Output)
	}
	// 问题摘要：包含错误行，且不把 "0 errors" 当问题
	if len(r.Problems) == 0 {
		t.Fatalf("未提取问题行:\n%s", r.Output)
	}
	joined := strings.Join(r.Problems, "\n")
	if !strings.Contains(joined, "TS2304") {
		t.Errorf("问题摘要缺真正的错误: %v", r.Problems)
	}
	if strings.Contains(joined, "0 errors") {
		t.Errorf("把成功汇总误报成问题: %v", r.Problems)
	}
	// 噪声行数要显著少于原始输出（这里是 4 行 vs 原始十几行）
	if lines := strings.Count(r.Output, "\n") + 1; lines > 8 {
		t.Errorf("整理后仍有 %d 行，太长:\n%s", lines, r.Output)
	}
}

/*
中文输出：真 PTY 下既要保证不乱码，也要保证按两列宽折行。

locale 与宽字符是两个独立故障点：前者让中文变成 <00ad><0096>，
后者让折行位置和光标定位错位。一起测。
*/
func TestTermResultChineseReadable(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-cn", "", "AI", 60, 20)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	sess, _ := s.Get(info.ID)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		idle := sess.gotOutput && time.Since(sess.lastOut) > 80*time.Millisecond
		sess.mu.Unlock()
		if idle {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 用 printf 输出纯中文，避免命令回显本身带来的 locale 干扰
	out, err := s.RunTerm(context.Background(), info.ID, `printf '构建失败：找不到模块\n详细原因：依赖缺失\n'`)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var jr termResult
	_ = json.Unmarshal([]byte(out), &jr)
	res, err := s.TermJobResult(context.Background(), info.ID, jr.Job, 10*time.Second, 0, 0)
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	var r termResult
	_ = json.Unmarshal([]byte(res), &r)

	if !strings.Contains(r.Output, "构建失败") {
		t.Fatalf("中文输出丢失或乱码:\n%s", r.Output)
	}
	// 乱码的典型形态：<00xx> 十六进制转义
	if strings.Contains(r.Output, "<00") {
		t.Fatalf("中文被转义成不可打印字符（locale 没生效）:\n%s", r.Output)
	}
	if !strings.Contains(r.Output, "依赖缺失") {
		t.Fatalf("第二行中文丢失:\n%s", r.Output)
	}
	// 中文行不该被截断或拆碎：两行内容应各自完整
	for _, want := range []string{"构建失败：找不到模块", "详细原因：依赖缺失"} {
		found := false
		for _, line := range strings.Split(r.Output, "\n") {
			if strings.TrimSpace(line) == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("行不完整，期望独立一行 %q:\n%s", want, r.Output)
		}
	}
}
