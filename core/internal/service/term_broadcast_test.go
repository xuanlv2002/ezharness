package service

import (
	"context"
	"testing"
	"time"

	"ezharness/core/internal/warp/sessionctx"
)

/*
run 发出后必须**立刻广播**清单，看板才能显示「AI 操作中」。

以前只有 SendTerm 广播了，RunTerm 漏了这一次：长任务跑着，标签上看不出有人
在控制，要等任务完成（那时占用已释放）才收到一次更新——用户看到的现象就是
「AI 明明在跑，界面却像没人用」。
*/
func TestRunTermBroadcastsBusyImmediately(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	info, err := s.Create("t-busy", "", "AI", 120, 30)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 等提示符就绪，避免首屏输出干扰判定
	sess, _ := s.Get(info.ID)
	waitIdleScreen(t, sess, 3*time.Second)

	ch, cancel := s.Subscribe()
	defer cancel()
	// 清掉订阅前的存量帧
	for {
		select {
		case <-ch:
			continue
		default:
		}
		break
	}

	ctx := sessionctx.WithIdentity(context.Background(), "sess-busy", "会话 busy")
	if _, err := s.RunTerm(ctx, info.ID, "sleep 3"); err != nil {
		t.Fatalf("run: %v", err)
	}

	// 应该很快收到一帧 terminals 且该终端 aiBusy=true
	deadline := time.After(2 * time.Second)
	for {
		select {
		case f := <-ch:
			if f.Type != "terminals" {
				continue
			}
			for _, it := range f.Sessions {
				if it.ID == info.ID && it.AIbusy {
					if it.Owner != "会话 busy" {
						t.Fatalf("广播的 owner 应是展示名，得 %q", it.Owner)
					}
					return // 成功
				}
			}
		case <-deadline:
			t.Fatal("run 之后没有广播 aiBusy=true 的清单帧——看板不会显示「AI 操作中」")
		}
	}
}

/* waitIdleScreen 等 shell 首屏输出结束（gotOutput 且已静默）。 */
func waitIdleScreen(t *testing.T, sess *TermSession, max time.Duration) {
	t.Helper()
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		sess.mu.Lock()
		idle := sess.gotOutput && time.Since(sess.lastOut) > 80*time.Millisecond
		sess.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}
