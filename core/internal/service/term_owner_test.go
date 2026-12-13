package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"ezharness/core/internal/warp/sessionctx"
)

/*
占用互斥的键必须是**唯一会话 ID**，不能是标题。

两条会话的首条消息相同（都发「你好」、或从同一话题分出两个分支）时标题一样；
以前拿标题当键，两个会话能同时往同一个终端写命令，一轮结束还会把别人的占用
释放掉。这里直接用同名的两个会话 ID 验证互斥与释放都按 ID 走。
*/
func TestTermOwnerUsesSessionIDNotTitle(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-id", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 两个会话 ID 不同、展示名完全相同（模拟标题撞车）
	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 你好")
	ctxB := sessionctx.WithIdentity(context.Background(), "sess-B", "会话 你好")

	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)
	go func() { _, _ = s.SendTerm(ctxA, info.ID, "sleep 2") }()
	time.Sleep(200 * time.Millisecond)

	sess := mustSess(t, s, info.ID)
	sess.mu.Lock()
	owner, ownerName := sess.owner, sess.ownerName
	sess.mu.Unlock()
	if owner != "sess-A" {
		t.Fatalf("占用键应是会话 ID，得 %q", owner)
	}
	if ownerName != "会话 你好" {
		t.Fatalf("展示名应单独保存，得 %q", ownerName)
	}

	// 同名会话 B 必须被拒（标题相同时以前会放行）
	_, err = s.SendTerm(ctxB, info.ID, "echo from-b")
	if err == nil {
		t.Fatal("同名但不同会话应被拒")
	}
	if !strings.Contains(err.Error(), "会话 你好") {
		t.Fatalf("拒绝信息应给出展示名: %v", err)
	}

	// B 的轮结束不能释放 A 的占用
	s.ReleaseOwner(context.Background(), "sess-B")
	sess.mu.Lock()
	stillOwner := sess.owner
	sess.mu.Unlock()
	if stillOwner != "sess-A" {
		t.Fatalf("B 释放不该动 A 的占用，得 %q", stillOwner)
	}
}

/* 同一终端上已有命令在跑时，第二条 send 被拒（输出交织会分不清谁写的）。 */
func TestTermSendRejectsConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, _ := s.Create("t-conc", "", "AI", 120, 30)
	ctx := sessionctx.WithIdentity(context.Background(), "sess-C", "会话 C")
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	go func() { _, _ = s.SendTerm(ctx, info.ID, "sleep 2") }()
	time.Sleep(200 * time.Millisecond)
	if _, err := s.SendTerm(ctx, info.ID, "echo second"); err == nil || !strings.Contains(err.Error(), "还有一条命令") {
		t.Fatalf("并发 send 应被拒: %v", err)
	}
}

/* shell 退出时正在等的 send 必须立刻返回错误，不能等满 10 秒。 */
func TestTermSendFailsWhenShellExits(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-exit", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	ctx := sessionctx.WithIdentity(context.Background(), "sess-X", "会话 X")
	waitIdleScreen(t, mustSess(t, s, info.ID), 3*time.Second)

	ret := make(chan error, 1)
	go func() {
		_, e := s.SendTerm(ctx, info.ID, "sleep 30")
		ret <- e
	}()
	time.Sleep(300 * time.Millisecond)
	_, _ = s.CloseTerm(info.ID)

	select {
	case e := <-ret:
		if e == nil {
			t.Fatal("shell 已退出，send 应报错")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shell 退出后 send 还在等（应立刻返回）")
	}
}

/* 哨兵 token 必须带随机后缀：可预测的话，命令输出里打出同样的序列就会被误认完成。 */
func TestTermSentinelTokenRandom(t *testing.T) {
	seen := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok := randHex(4)
			mu.Lock()
			defer mu.Unlock()
			if len(tok) != 8 {
				t.Errorf("token 应是 8 位十六进制，得 %q", tok)
			}
			if seen[tok] {
				t.Errorf("token 重复: %q", tok)
			}
			seen[tok] = true
		}()
	}
	wg.Wait()
}

/* mustSess 取会话（测试辅助）。 */
func mustSess(t *testing.T, s *TerminalService, id string) *TermSession {
	t.Helper()
	sess, ok := s.get(id)
	if !ok {
		t.Fatalf("终端 %s 不存在", id)
	}
	return sess
}
