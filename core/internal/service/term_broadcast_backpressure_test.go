package service

import (
	"testing"
	"time"
)

/*
慢消费者丢帧不能丢「谁在占用」：清单帧必须能追上最新状态。

广播用非阻塞投递（不能为了一个卡顿的标签拖死 PTY 读泵），所以队列满了会丢
data 帧——这个可以接受，重连 hello 会回放快照。但清单帧丢的是占用状态，看板
会永久显示错的「AI 操作中」。长任务刷屏时 data 帧很快占满队列，清单帧正好夹
在中间就丢了，这是真实会发生的。
*/
func TestTerminalsFrameSurvivesBackpressure(t *testing.T) {
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	ch, cancel := s.Subscribe()
	defer cancel()

	// 用 data 帧把队列塞满
	for i := 0; i < termSubsBuf+5; i++ {
		s.broadcast(TermFrame{Type: "data", ID: "t1", Data: []byte("x")})
	}
	// 队列全满时投递清单帧：它应该被暂存而不是永久丢弃
	s.broadcast(TermFrame{Type: "terminals", Sessions: []TermInfo{{ID: "t1", AIbusy: true, Owner: "会话 A"}}})
	// 再来一次更新的清单（覆盖旧快照）
	s.broadcast(TermFrame{Type: "terminals", Sessions: []TermInfo{{ID: "t1", AIbusy: false}}})

	// 消费一段，队列腾出空位后应补发**最新**那份清单
	var last *TermFrame
	deadline := time.After(2 * time.Second)
	for {
		select {
		case f := <-ch:
			if f.Type == "terminals" {
				cp := f
				// 继续收，看后面还有没有更新的
				last = &cp
				for {
					select {
					case f2 := <-ch:
						if f2.Type == "terminals" {
							cp2 := f2
							last = &cp2
						}
						continue
					default:
					}
					break
				}
				if len(last.Sessions) == 1 && !last.Sessions[0].AIbusy {
					return // 拿到了最新状态
				}
			}
		case <-deadline:
			if last == nil {
				t.Fatal("清单帧在背压下彻底丢失——看板会永久显示过期的占用状态")
			}
			t.Fatalf("清单帧补发了但不是最新状态: %+v", last.Sessions)
		}
	}
}

/* 没有背压时行为不变：每一帧都按序到达。 */
func TestTerminalsFrameOrderedWithoutBackpressure(t *testing.T) {
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	ch, cancel := s.Subscribe()
	defer cancel()

	s.broadcast(TermFrame{Type: "terminals", Sessions: []TermInfo{{ID: "t1", AIbusy: true}}})
	s.broadcast(TermFrame{Type: "data", ID: "t1", Data: []byte("hello")})
	s.broadcast(TermFrame{Type: "terminals", Sessions: []TermInfo{{ID: "t1", AIbusy: false}}})

	want := []string{"terminals", "data", "terminals"}
	for i, w := range want {
		select {
		case f := <-ch:
			if f.Type != w {
				t.Fatalf("第 %d 帧应为 %s，得 %s", i, w, f.Type)
			}
		case <-time.After(time.Second):
			t.Fatalf("第 %d 帧（%s）没到", i, w)
		}
	}
}

/* 取消订阅后不再投递（防止向已关闭的订阅者写）。 */
func TestUnsubscribeStopsDelivery(t *testing.T) {
	s := NewTerminalService(t.TempDir())
	defer s.Shutdown(time.Second)
	ch, cancel := s.Subscribe()
	cancel()
	s.broadcast(TermFrame{Type: "terminals", Sessions: nil})
	select {
	case f := <-ch:
		t.Fatalf("取消订阅后不应再收到帧: %+v", f)
	case <-time.After(200 * time.Millisecond):
	}
}
