package domain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xuanlv2002/ezloop/core"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
)

/* fakeModelProvider 立即返回固定回复（无工具调用，一轮即完成）。 */
type fakeModelProvider struct{}

func (fakeModelProvider) Name() string { return "fake" }
func (fakeModelProvider) Invoke(_ context.Context, _ *types.ModelRequest) (*types.ModelResponse, error) {
	return &types.ModelResponse{Content: "ok"}, nil
}

/* StartRun 不得死锁：模型视图过滤须在会话锁内安全取用（重入锁即卡死发消息）。 */
func TestStartRunNoDeadlock(t *testing.T) {
	s := &Session{}
	s.setHistory([]types.Message{
		{Role: types.RoleSystem, Content: "sys"},
		{Role: types.RoleUser, Content: "q1"},
		{Role: types.RoleUser, Content: "<context_trim>\n摘要\n</context_trim>"},
		{Role: types.RoleUser, Content: "q2"},
	})
	agent := core.NewAgent(fakeModelProvider{})
	s.Attach(Wiring{Agent: agent})

	done := make(chan struct{})
	go func() {
		defer close(done)
		h, _, err := s.StartRun(context.Background(), "hello", nil)
		if err != nil {
			t.Error(err)
			return
		}
		state, waitErr := h.Wait()
		s.FinishRun(state, waitErr)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("StartRun deadlocked (modelView re-entering session lock)")
	}
}

func mkMsgs(n int) []types.Message {
	out := make([]types.Message, 0, n)
	for i := 0; i < n; i++ {
		role := types.RoleUser
		if i%2 == 1 {
			role = types.RoleAssistant
		}
		out = append(out, types.Message{Role: role, Content: "m"})
	}
	return out
}

/* modelView：最后 marker 向上 kept+1 次完整交互 + marker + 之后；无 marker 全量。 */
func TestModelViewFromLastMarker(t *testing.T) {
	s := &Session{}
	s.setHistory([]types.Message{
		{Role: types.RoleUser, Content: "f1"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要：早期\n</context_trim>"},
		{Role: types.RoleUser, Content: "t1"},
		{Role: types.RoleUser, Content: "t2"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要：近期\n</context_trim>"},
		{Role: types.RoleUser, Content: "q3"},
	})
	view := s.ModelView()
	// 最后 marker kept=1 → 两次交互 + marker + 之后 = [t1, t2, marker2, q3]
	if len(view) != 4 || view[0].Content != "t1" || !hooks.IsTrimMarker(view[2]) || view[3].Content != "q3" {
		t.Fatalf("view = kept exchanges + marker + after: %+v", view)
	}
	// 渲染视图仍全量
	if len(s.History()) != 6 {
		t.Fatal("history must keep full for rendering")
	}

	s2 := &Session{}
	s2.setHistory(mkMsgs(4))
	if len(s2.ModelView()) != 4 {
		t.Fatal("no marker = full view")
	}
}

/* FinishRun：trim 轮的折叠段与视图起点前档案合并，跨轮不丢。 */
func TestFinishRunMergesTrimmedArchive(t *testing.T) {
	s := &Session{}
	// 上轮落定的全量：marker1 尾插在 q2 轮内（触发点，时间序）
	s.setHistory([]types.Message{
		{Role: types.RoleSystem, Content: "sys"},
		{Role: types.RoleUser, Content: "q1"},
		{Role: types.RoleAssistant, Content: "a1"},
		{Role: types.RoleUser, Content: "q2"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要\n</context_trim>"},
	})
	// 本轮从视图 [q1,a1,q2,marker1] 起（marker 回溯 kept=1 → 两次交互），
	// 又 trim 折叠 [q1,a1]，保留 q2 交互 + marker1 + q3 + 新 marker2
	state := &types.LoopState{Metadata: map[string]any{}}
	state.Messages = []types.Message{
		{Role: types.RoleSystem, Content: "sys"},
		{Role: types.RoleUser, Content: "q2"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要\n</context_trim>"},
		{Role: types.RoleUser, Content: "q3"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要2\n</context_trim>"},
	}
	state.Metadata["trim_folded"] = []types.Message{
		{Role: types.RoleUser, Content: "q1"},
		{Role: types.RoleAssistant, Content: "a1"},
	}
	s.FinishRun(state, nil)
	var got []types.Message
	for _, m := range s.History() { // 渲染/落盘视角不含 system
		if m.Role != types.RoleSystem {
			got = append(got, m)
		}
	}
	// 追加式档案：q1,a1（本轮折叠原文）+ q2 + marker1 + q3 + 新 marker2
	if len(got) != 6 || got[0].Content != "q1" || got[1].Content != "a1" || got[2].Content != "q2" ||
		!hooks.IsTrimMarker(got[3]) || got[4].Content != "q3" || !hooks.IsTrimMarker(got[5]) {
		var sb strings.Builder
		for _, m := range got {
			sb.WriteString(string(m.Role) + ":" + m.Content + " | ")
		}
		t.Fatalf("history wrong: %s", sb.String())
	}
}

/*
FinishRun 非 trim 轮同样 MergeFull：trim 之后的本轮模型视图只是 marker 起的一段，
不能拿它替换整个内存历史（会把 marker 前的档案抹掉、分叉锚点与盘上 trace 错位）。
*/
func TestFinishRunKeepsArchiveAfterTrimRound(t *testing.T) {
	s := &Session{}
	s.setHistory([]types.Message{
		{Role: types.RoleUser, Content: "q0"},
		{Role: types.RoleAssistant, Content: "a0"},
		{Role: types.RoleUser, Content: "q1"},
		{Role: types.RoleAssistant, Content: "a1"},
		{Role: types.RoleUser, Content: "q2"},
		{Role: types.RoleAssistant, Content: "a2"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要\n</context_trim>"},
		{Role: types.RoleUser, Content: "q3"},
	})
	// 本轮从模型视图（q1 起）开始，无新的 trim
	state := &types.LoopState{Metadata: map[string]any{}}
	state.Messages = []types.Message{
		{Role: types.RoleUser, Content: "q1"},
		{Role: types.RoleAssistant, Content: "a1"},
		{Role: types.RoleUser, Content: "q2"},
		{Role: types.RoleAssistant, Content: "a2"},
		{Role: types.RoleUser, Content: "<context_trim kept=\"1\">\n摘要\n</context_trim>"},
		{Role: types.RoleUser, Content: "q3"},
		{Role: types.RoleAssistant, Content: "a3"},
		{Role: types.RoleUser, Content: "q4"},
		{Role: types.RoleAssistant, Content: "a4"},
	}
	s.FinishRun(state, nil)
	hist := s.History()
	if len(hist) != 11 || hist[0].Content != "q0" || hist[2].Content != "q1" || hist[10].Content != "a4" {
		t.Fatalf("history shrunk or misordered: len=%d %+v", len(hist), hist)
	}
}

/*
	流式快照回放：增量帧累积成 stream.snapshot 进回放缓存，model_end 落定后

丢弃（切回分支/断线重连时 in-flight 内容靠它重建）。
*/
func TestStreamSnapshotReplay(t *testing.T) {
	s := &Session{
		subs:        map[chan Frame]struct{}{},
		pending:     map[string]Event{},
		snapAcc:     map[string]*StreamSnapshot{},
		snapIdx:     map[string]int{},
		snapFlushed: map[string]int{},
	}
	publish := func(typ string, data any) {
		s.Publish(Event{Type: typ, Ts: time.Now().UnixMilli(), Data: Raw(data)})
	}

	publish("loop_start", "hi")
	publish("model_chunk", "你")
	publish("model_chunk", "好")
	publish("reasoning_chunk", "想一想")
	s.cur = &runState{} // 回放走 turnFrames 的前提是轮在进行中

	var frame Event
	found := false
	for _, b := range s.replayFramesLocked() {
		var e Event
		if json.Unmarshal(b, &e) == nil && e.Type == "stream.snapshot" {
			frame, found = e, true
		}
	}
	if !found {
		t.Fatal("stream.snapshot must be in replay frames")
	}
	var snap StreamSnapshot
	if err := json.Unmarshal(frame.Data, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Content != "你好" || snap.Reasoning != "想一想" {
		t.Fatalf("snapshot: %+v", snap)
	}

	// 构造期工具增量也进快照；model_end 后快照让位聚合帧
	publish("tool_chunk", map[string]any{"index": 0, "nameDelta": "write_", "argsDelta": `{"path"`})
	publish("model_end", ModelEndData{Content: "你好", Reasoning: "想一想"})
	for _, b := range s.replayFramesLocked() {
		var e Event
		if json.Unmarshal(b, &e) == nil && e.Type == "stream.snapshot" {
			t.Fatal("model_end 后快照帧应丢弃")
		}
	}
}

/*
慢消费者满缓冲：高频增量可丢，生命周期帧必须挤掉旧帧送达。丢了
tool_start/model_end 前端会一直停在「模型思考中」且看不到工具卡。
*/
func TestPublishKeepsLifecycleFrames(t *testing.T) {
	s := &Session{
		subs:        map[chan Frame]struct{}{},
		pending:     map[string]Event{},
		snapAcc:     map[string]*StreamSnapshot{},
		snapIdx:     map[string]int{},
		snapFlushed: map[string]int{},
	}
	ch := make(chan Frame, subBuffer)
	s.subs[ch] = struct{}{}

	for i := 0; i < subBuffer; i++ {
		s.Publish(Event{Type: "model_chunk", Data: Raw("x")})
	}
	s.Publish(Event{Type: "tool_start", Data: Raw(ToolStartData{ID: "c1", Name: "terminal"})})
	// 满缓冲时增量直接丢弃，不能把刚送达的 tool_start 挤掉
	s.Publish(Event{Type: "reasoning_chunk", Data: Raw("y")})

	if len(ch) != subBuffer {
		t.Fatalf("buffer len = %d, want %d", len(ch), subBuffer)
	}
	var last Frame
	sawTool := false
	for i := 0; i < subBuffer; i++ {
		f := <-ch
		if f.Type == "tool_start" {
			sawTool = true
		}
		last = f
	}
	if !sawTool {
		t.Fatal("tool_start must not be dropped")
	}
	if last.Type != "tool_start" {
		t.Fatalf("delta must be dropped when buffer is full, last frame = %s", last.Type)
	}
}

/* StartRunFor 按叶 ID 投递：compact 换代后拒绝，不写到新会话。 */
func TestStartRunForRejectsChangedSession(t *testing.T) {
	s := &Session{}
	s.ID = "s1"
	_, _, err := s.StartRunFor("s2", context.Background(), "hello", nil)
	if !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("StartRunFor changed session = %v", err)
	}
}
