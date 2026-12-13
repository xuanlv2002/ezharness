package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

/*
分页取行：text(n, offset) 从末尾往回给一段，lineCount 给总行数。

共享终端的缓存区以前只能读末尾 N 行（回滚还只有 500 行），长任务最早的
报错根本看不到；分页后 offset 能一直翻到第一页。
*/
func TestScreenTextPaging(t *testing.T) {
	sc := newTermScreen(20, 4)
	for i := 1; i <= 60; i++ {
		sc.write([]byte(fmt.Sprintf("line-%02d\r\n", i)))
	}
	total := sc.lineCount()
	if total < 50 {
		t.Fatalf("总行数应含回滚，得 %d", total)
	}
	// 末尾 10 行
	tail := sc.text(10, 0)
	if !strings.Contains(tail, fmt.Sprintf("line-%02d", total)) {
		t.Fatalf("末尾页应含最后一行: %q", tail)
	}
	// 往前翻一页：offset=10 取再上面 10 行
	prev := sc.text(10, 10)
	if prev == "" || prev == tail {
		t.Fatalf("offset=10 应取到不同的一段: %q", prev)
	}
	last := strings.Split(tail, "\n")
	first := strings.Split(prev, "\n")
	if strings.Contains(prev, last[len(last)-1]) {
		t.Fatalf("页码重叠：上一页不该包含本页末行 %q", last[len(last)-1])
	}
	_ = first
	// 翻到顶：offset 大于总行数时给空而不报错
	if got := sc.text(10, total+50); got != "" {
		t.Fatalf("offset 超界应给空页，得 %q", got)
	}
}

/*
ReadTerm 真实链路：read 默认给末尾一段并带 totalLines/range；offset 往前
翻能一直翻到第一页。用真 PTY 跑 seq 造确定性行数。
*/
func TestReadTermPaging(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-page", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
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

	if _, err := s.SendTerm(context.Background(), info.ID, "seq 1 800"); err != nil {
		t.Fatalf("send: %v", err)
	}

	var page termResult
	out, err := s.ReadTerm(context.Background(), info.ID, 50, 0, 0)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	_ = json.Unmarshal([]byte(out), &page)
	if page.TotalLines < 700 {
		t.Fatalf("总行数应覆盖 seq 输出，得 %d（range=%s）", page.TotalLines, page.Range)
	}
	if page.Range == "" || page.NextOffset == 0 {
		t.Fatalf("应带分页视图: range=%q nextOffset=%d", page.Range, page.NextOffset)
	}
	if !strings.Contains(page.Output, "800") {
		t.Fatalf("末尾页应含 800: %q", page.Output)
	}

	// 用 nextOffset 往前翻，拿到更早的一段
	prevOut, err := s.ReadTerm(context.Background(), info.ID, 50, page.NextOffset, 0)
	if err != nil {
		t.Fatalf("read prev: %v", err)
	}
	var prev termResult
	_ = json.Unmarshal([]byte(prevOut), &prev)
	if prev.Output == page.Output {
		t.Fatal("往前翻应拿到不同的一段")
	}
	if prev.Range == "" {
		t.Fatalf("往前翻也要给区间: %+v", prev.Range)
	}
}
