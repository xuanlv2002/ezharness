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

	if _, err := s.RunTerm(ctxA, info.ID, "sleep 3"); err != nil {
		t.Fatalf("A run: %v", err)
	}
	sess, _ := s.Get(info.ID)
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

/*
在途任务完成只解除**发起者**的占用：A 起任务 → A 轮结束释放 → B 占用同一终端 →
A 的旧任务完成时不能把 B 的锁清掉。
*/
func TestTermJobDoneKeepsOtherOwner(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-keep", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	ctxA := sessionctx.WithIdentity(context.Background(), "sess-A", "会话 A")

	out, err := s.RunTerm(ctxA, info.ID, "sleep 1; echo done-a")
	if err != nil {
		t.Fatalf("A run: %v", err)
	}
	var jr termResult
	_ = json.Unmarshal([]byte(out), &jr)

	sess, _ := s.Get(info.ID)
	// 模拟 A 这一轮结束：占用被释放（任务仍在跑）
	s.ReleaseOwner(context.Background(), "sess-A")
	sess.mu.Lock()
	sess.owner = "sess-B" // B 抢到了这个终端
	sess.ownerName = "会话 B"
	sess.mu.Unlock()

	// 等 A 的任务跑完（哨兵到达 → onJobDone）
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		j := sess.jobs[jr.Job]
		done := j != nil && j.done
		sess.mu.Unlock()
		if done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	sess.mu.Lock()
	owner := sess.owner
	sess.mu.Unlock()
	if owner != "sess-B" {
		t.Fatalf("旧任务完成不该清掉新占用者的锁，得 owner=%q", owner)
	}
}

/*
shell 退出时在途任务必须被判失败，不能永远停在 running。

以前哨兵不会再来，result 一直回「仍在运行，稍后再查」，模型会无限轮询一个
已经死掉的任务。
*/
func TestTermJobFailsWhenShellExits(t *testing.T) {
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
	out, err := s.RunTerm(ctx, info.ID, "sleep 30")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var jr termResult
	_ = json.Unmarshal([]byte(out), &jr)

	// 直接杀掉 shell（模拟崩溃）
	sess, _ := s.Get(info.ID)
	if _, err := s.CloseTerm(info.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	_ = sess

	sess2 := sess
	/* 关终端 = 杀进程树，waitPump 会在 cmd.Wait 返回后置失败——稍等它跑完 */
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess2.mu.Lock()
		j := sess2.jobs[jr.Job]
		done := j != nil && j.done
		sess2.mu.Unlock()
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	sess2.mu.Lock()
	j := sess2.jobs[jr.Job]
	done, failed := false, ""
	if j != nil {
		done, failed = j.done, j.failed
	}
	sess2.mu.Unlock()
	if !done {
		t.Fatal("shell 退出后在途任务应被判结束（不能永远 running）")
	}
	if failed == "" {
		t.Fatal("应记录失败原因（shell 已退出）")
	}
}

/* 同一终端上已有在途任务时，第二条 run 被拒（输出交织会让 result 分段不可靠）。 */
func TestTermRunRejectsConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, _ := s.Create("t-conc", "", "AI", 120, 30)
	ctx := sessionctx.WithIdentity(context.Background(), "sess-C", "会话 C")
	if _, err := s.RunTerm(ctx, info.ID, "sleep 2"); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if _, err := s.RunTerm(ctx, info.ID, "echo second"); err == nil || !strings.Contains(err.Error(), "已有任务") {
		t.Fatalf("并发 run 应被拒: %v", err)
	}
}

/*
job id 必须不可预测：以前是 j1/j2，命令输出里恰好打出 "7777;j1;0"
（cat 一份含哨兵的日志）会被当成本任务的完成哨兵，任务提前判成功。
*/
func TestTermJobIDNotPredictable(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, _ := s.Create("t-jid", "", "AI", 120, 30)
	ctx := sessionctx.WithIdentity(context.Background(), "sess-J", "会话 J")
	out, _ := s.RunTerm(ctx, info.ID, "sleep 2")
	var jr termResult
	_ = json.Unmarshal([]byte(out), &jr)
	if jr.Job == "j1" || len(jr.Job) < 6 {
		t.Fatalf("job id 应带随机后缀，得 %q", jr.Job)
	}
}
