package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/ext/fs"
	"github.com/xuanlv2002/ezloop/types"
)

/* memFS 内存文件系统（测试用）。 */
type memFS map[string][]byte

func (m memFS) Read(_ context.Context, p string) ([]byte, error) {
	if d, ok := m[p]; ok {
		return d, nil
	}
	return nil, os.ErrNotExist
}
func (m memFS) Write(_ context.Context, p string, data []byte) error {
	m[p] = append([]byte(nil), data...)
	return nil
}
func (m memFS) Append(_ context.Context, p string, data []byte) error {
	m[p] = append(m[p], data...)
	return nil
}
func (m memFS) List(_ context.Context, dir string) ([]fs.Entry, error) {
	prefix := strings.TrimSuffix(dir, "/") + "/"
	seen := map[string]fs.Entry{}
	for p := range m {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		parts := strings.Split(rest, "/")
		if len(parts) == 1 {
			seen[rest] = fs.Entry{Name: rest}
		} else {
			seen[parts[0]] = fs.Entry{Name: parts[0], IsDir: true}
		}
	}
	out := make([]fs.Entry, 0, len(seen))
	for _, e := range seen {
		out = append(out, e)
	}
	return out, nil
}
func (m memFS) Edit(_ context.Context, p, oldText, newText string) (int, error) {
	d, ok := m[p]
	if !ok {
		return 0, os.ErrNotExist
	}
	n := strings.Count(string(d), oldText)
	if n == 0 {
		return 0, fmt.Errorf("not found in %s", p)
	}
	m[p] = []byte(strings.ReplaceAll(string(d), oldText, newText))
	return n, nil
}

/* fakeProvider 返回固定摘要文本。 */
type fakeProvider struct{ reply string }

func (f fakeProvider) Name() string { return "fake" }
func (f fakeProvider) Invoke(_ context.Context, req *types.ModelRequest) (*types.ModelResponse, error) {
	return &types.ModelResponse{Content: f.reply}, nil
}

func newTestState(msgs []types.Message) *types.LoopState {
	return &types.LoopState{Messages: msgs, Tools: types.NewToolRegistry(), Metadata: map[string]any{}}
}

/* 标题推导须跳过系统记录（agent_status/resource_change/end_reason 都是 role=user 的注入消息） */
func TestFirstUserTitleSkipsSystemNotes(t *testing.T) {
	msgs := []types.Message{
		{Role: types.RoleUser, Content: "<agent_status>\n水位 50%\n</agent_status>"},
		{Role: types.RoleUser, Content: "<resource_change>\n- 新增技能 x\n</resource_change>"},
		{Role: types.RoleUser, Content: "<end_reason>\n（系统自动记录的轮次收尾信息，非用户发言，无需回应）\n</end_reason>"},
		{Role: types.RoleAssistant, Content: "答"},
		{Role: types.RoleUser, Content: "  真正的用户问题  "},
	}
	if got := FirstUserTitle(msgs); got != "真正的用户问题" {
		t.Fatalf("expect real user text, got %q", got)
	}
	if got := FirstUserTitle(msgs[:3]); got != "未命名话题" {
		t.Fatalf("all-system window should be untitled, got %q", got)
	}
}

/* remind 收尾段：错误轮须落错误详情（换行压平、超长截断） */
func TestRemindEndNoteErrorDetail(t *testing.T) {
	h := NewRemind(memFS{}, NewStore(memFS{}, "t1"), func() int { return 0 }, 1000, nil, nil, nil, nil)
	long := strings.Repeat("错", 400)
	state := &types.LoopState{StopReason: types.StopError, LastError: fmt.Errorf("boom\nline2 %s", long)}
	if err := h.OnEnd(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	last := state.Messages[len(state.Messages)-1].Content
	if !strings.Contains(last, "结束原因：执行出错") {
		t.Fatalf("missing stop reason, got %q", last)
	}
	if !strings.Contains(last, "错误详情：boom line2") {
		t.Fatalf("newline not flattened, got %q", last)
	}
	if i := strings.Index(last, "错误详情："); i >= 0 && len([]rune(last[i:])) > 300+20 {
		t.Fatalf("detail not truncated to ~300 runes, got %d", len([]rune(last[i:])))
	}
}

func TestSysPromptSingleSystem(t *testing.T) {
	sys := NewSysPrompt("base", "summary")
	state := newTestState([]types.Message{{Role: types.RoleUser, Content: "hi"}})
	if err := sys.OnStart(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if len(state.Messages) != 2 || state.Messages[0].Role != types.RoleSystem {
		t.Fatal("sysprompt must prepend single system message")
	}
	if state.Messages[0].Content != "base\n\nsummary" {
		t.Fatalf("render wrong: %q", state.Messages[0].Content)
	}
}

/* 三层加载的第 2 层（load_skill）已下沉 ezloop ext/hook/skilltool（测试随迁）。 */

/* remind 变更段：首轮只建基线零变更消息。 */
func TestRemindFirstRoundBaselineOnly(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	_ = fsys.Write(ctx, "memory/skills/pdf/SKILL.md", []byte("---\nname: pdf---\n步骤"))
	store := NewStore(fsys, "t1")
	h := NewRemind(fsys, store, func() int { return 0 }, 1000,
		func() []StatusMcp { return nil }, nil, nil, nil)
	state := newTestState([]types.Message{{Role: types.RoleUser, Content: "q"}})
	if err := h.OnStart(ctx, state); err != nil {
		t.Fatal(err)
	}
	resChange, status := 0, 0
	for _, m := range state.Messages {
		if strings.Contains(m.Content, "<"+ResChangeTag+">") {
			resChange++
		}
		if strings.Contains(m.Content, "<"+StatusTag+">") {
			status++
		}
	}
	if resChange != 0 {
		t.Fatalf("first round: no resource_change, got %d", resChange)
	}
	if status != 1 {
		t.Fatalf("snapshot always present, got %d", status)
	}
	if store.ResSnap() == nil {
		t.Fatal("baseline must be established on first round")
	}
}

/* remind 变更段：二轮检测到技能新增 → 恰一条 resource_change 在 agent_status 前，附 available 清单。 */
func TestRemindResChangeInsertedBeforeStatus(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	store := NewStore(fsys, "t1")
	mcpList := func() []StatusMcp { return []StatusMcp{{Name: "ctx7", Desc: "查库文档"}} }
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, mcpList, nil, nil, nil)
	state1 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}})
	if err := h.OnStart(ctx, state1); err != nil {
		t.Fatal(err)
	} // 首轮建基线

	_ = fsys.Write(ctx, "memory/skills/pdf/SKILL.md",
		[]byte("---\nname: pdf\ndescription: PDF 处理\n---\n步骤"))
	state2 := newTestState([]types.Message{
		{Role: types.RoleUser, Content: "q1"},
		{Role: types.RoleUser, Content: "q2"},
	})
	if err := h.OnStart(ctx, state2); err != nil {
		t.Fatal(err)
	}
	// 序列应为 [q1, resource_change, agent_status, q2]
	if len(state2.Messages) != 4 {
		t.Fatalf("messages = %d, want 4: %+v", len(state2.Messages), state2.Messages)
	}
	change := state2.Messages[1].Content
	if !strings.Contains(change, "新增技能 pdf：PDF 处理") {
		t.Fatalf("resource_change missing: %q", change)
	}
	if !strings.Contains(change, "<skill_change>") {
		t.Fatalf("skill_change tag missing: %q", change)
	}
	if avail := availableLine(change, "available_skills:"); !strings.Contains(avail, "pdf") {
		t.Fatalf("available_skills line missing pdf: %q", change)
	}
	// 只有变化的类别才有标签，MCP 没变不出 mcp_change 标签
	if strings.Contains(change, "<mcp_change>") || strings.Contains(change, "available_mcps:") {
		t.Fatalf("unchanged mcp must not be reported: %q", change)
	}
	if !strings.Contains(change, "<"+ResChangeTag+">") || strings.Contains(change, "<res_change>") {
		t.Fatalf("tag must be %s: %q", ResChangeTag, change)
	}
	if !strings.Contains(state2.Messages[2].Content, "<"+StatusTag+">") {
		t.Fatalf("snapshot not after resource_change: %q", state2.Messages[2].Content)
	}
}

/* resource_change 清单：全部资源都列，停用的逐条标「（已停用）」（与技能一致）。 */
func TestResChangeListsDisabledInline(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	_ = fsys.Write(ctx, "memory/skills/pdf/SKILL.md", []byte("---\nname: pdf\ndescription: PDF 处理\n---\n步骤"))
	store := NewStore(fsys, "t1")
	mcpOn := func() []StatusMcp { return []StatusMcp{{Name: "ctx7", Desc: "查库文档"}} }
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, mcpOn, nil, nil, nil)
	h.SetMcpOff(func() []string { return nil })
	s1 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}})
	if err := h.OnStart(ctx, s1); err != nil {
		t.Fatal(err)
	}
	// 新增一个停用的 MCP → 条目带「已停用」，清单里逐条列名标「（已停用）」且不带描述
	mcpOn = func() []StatusMcp { return []StatusMcp{{Name: "ctx7", Desc: "查库文档"}} }
	h.SetMcpOff(func() []string { return []string{"old-mcp"} })
	s2 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}, {Role: types.RoleUser, Content: "q2"}})
	if err := h.OnStart(ctx, s2); err != nil {
		t.Fatal(err)
	}
	change := s2.Messages[1].Content
	if !strings.Contains(change, "新增MCP 服务 old-mcp（已停用）") {
		t.Fatalf("new-disabled item should be marked: %q", change)
	}
	if !strings.Contains(change, "disabled_mcps: old-mcp") {
		t.Fatalf("disabled mcp should be listed in disabled_mcps: %q", change)
	}
	if avail := availableLine(change, "available_mcps:"); avail != "available_mcps: ctx7" {
		t.Fatalf("available_mcps should list enabled names only: %q", avail)
	}
}

/* 无变更轮次零 resource_change（不浮夸）。 */
func TestRemindNoChangeNoMessage(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	_ = fsys.Write(ctx, "memory/skills/pdf/SKILL.md", []byte("---\nname: pdf---\n步骤"))
	store := NewStore(fsys, "t1")
	h := NewRemind(fsys, store, func() int { return 0 }, 1000,
		func() []StatusMcp { return nil }, nil, nil, nil)
	s1 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}})
	_ = h.OnStart(ctx, s1) // 建基线
	s2 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q2"}})
	if err := h.OnStart(ctx, s2); err != nil {
		t.Fatal(err)
	}
	for _, m := range s2.Messages {
		if strings.Contains(m.Content, "<"+ResChangeTag+">") {
			t.Fatalf("no-change round must be silent: %q", m.Content)
		}
	}
}

/* remind 快照段：终端/浏览器清单进 <agent_status>；空/无闭包渲染"（无）"。 */
func TestRemindStatusTermTabs(t *testing.T) {
	mk := func(terms, tabs func() []string) *types.LoopState {
		h := NewRemind(memFS{}, NewStore(memFS{}, "t1"), func() int { return 0 }, 1000,
			func() []StatusMcp { return nil }, nil, terms, tabs)
		state := newTestState([]types.Message{{Role: types.RoleUser, Content: "q"}})
		if err := h.OnStart(context.Background(), state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	s := mk(func() []string { return []string{"编译监控（盯构建）[t1]", "爬虫[t2]"} },
		func() []string { return []string{"文档（React 文档）[b3]"} })
	body := s.Messages[0].Content
	for _, want := range []string{
		"当前运行中终端：编译监控（盯构建）[t1]、爬虫[t2]",
		"当前开启浏览器标签：文档（React 文档）[b3]",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %q", want, body)
		}
	}
	if strings.Contains(body, "整理上下文") {
		t.Fatal("normal round must not trip frontend timeline keyword")
	}
	empty := mk(nil, nil).Messages[0].Content
	if !strings.Contains(empty, "当前运行中终端：（无）") || !strings.Contains(empty, "当前开启浏览器标签：（无）") {
		t.Fatalf("nil probes must render （无）: %q", empty)
	}
}

/* remind 快照段：TUI 发起目录随轮 ctx 进 <agent_status>（只做提示）。 */
func TestRemindStatusTurnDir(t *testing.T) {
	h := NewRemind(memFS{}, NewStore(memFS{}, "t1"), func() int { return 0 }, 1000, nil, nil, nil, nil)
	state := newTestState([]types.Message{{Role: types.RoleUser, Content: "q"}})
	ctx := WithTurnDir(context.Background(), "/tmp/ez-work")
	if err := h.OnStart(ctx, state); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.Messages[0].Content, "终端工作目录：/tmp/ez-work") {
		t.Fatalf("missing turn dir in %q", state.Messages[0].Content)
	}
}

/* OnEnd：fork 不记收尾但 LastOutputAt 仍更新。 */
func TestRemindOnEndForkSkip(t *testing.T) {
	store := NewStore(memFS{}, "t1")
	h := NewRemind(memFS{}, store, func() int { return 0 }, 1000, nil, nil, nil, nil)
	state := &types.LoopState{ForkID: "f1", Messages: []types.Message{}}
	if err := h.OnEnd(context.Background(), state); err != nil {
		t.Fatal(err)
	}
	if len(state.Messages) != 0 {
		t.Fatalf("fork must not record end_reason, got %d msgs", len(state.Messages))
	}
	if store.LastOutputAt() == 0 {
		t.Fatal("LastOutputAt must be recorded even for fork")
	}
}

/* 事故回归：损坏（非法 JSON）的工具参数不得让整轮落盘静默失败。 */
func TestStoreOnEndSanitizesCorruptedArgs(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	store := NewStore(fsys, "t-corrupt")
	bad := json.RawMessage(`{"content":"半截`)
	state := newTestState([]types.Message{
		{Role: types.RoleUser, Content: "画个应用"},
		{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{
			{ID: "c1", Name: "write_file", Args: bad},
		}},
		{Role: types.RoleTool, ToolCallID: "c1", Content: "err"},
	})
	if err := store.OnEnd(ctx, state); err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Metadata["sessionstore_error"]; ok {
		t.Fatalf("fallback should recover, got error: %v", state.Metadata["sessionstore_error"])
	}
	snap, err := LoadSnap(ctx, fsys, "t-corrupt")
	if err != nil {
		t.Fatalf("session.json must persist despite corrupted args: %v", err)
	}
	if len(snap.Messages) != 3 {
		t.Fatalf("expect 3 messages persisted, got %d", len(snap.Messages))
	}
	if !json.Valid(snap.Messages[1].ToolCalls[0].Args) {
		t.Fatalf("persisted args must be valid JSON, got %s", snap.Messages[1].ToolCalls[0].Args)
	}
	if !strings.Contains(string(snap.Messages[1].ToolCalls[0].Args), "_corrupted_args") {
		t.Fatalf("persisted args should carry corruption marker, got %s", snap.Messages[1].ToolCalls[0].Args)
	}
}

/* 技能启停也是变更：停用报"停用技能"并从 available 清单消失，再启用报"启用技能"。 */
func TestRemindSkillToggleChanges(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	_ = fsys.Write(ctx, "memory/skills/pdf/SKILL.md", []byte("---\nname: pdf\ndescription: PDF 处理\n---\n步骤"))
	store := NewStore(fsys, "t1")
	disabled := func() []string { return nil }
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, nil, func() []string { return disabled() }, nil, nil)
	state1 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}})
	if err := h.OnStart(ctx, state1); err != nil {
		t.Fatal(err)
	} // 首轮建基线（启用）

	disabled = func() []string { return []string{"pdf"} }
	state2 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}, {Role: types.RoleUser, Content: "q2"}})
	if err := h.OnStart(ctx, state2); err != nil {
		t.Fatal(err)
	}
	change := state2.Messages[1].Content
	if !strings.Contains(change, "停用技能 pdf") || strings.Contains(availableLine(change, "available_skills:"), "pdf") || !strings.Contains(change, "disabled_skills: pdf") {
		t.Fatalf("disable round wrong: %q", change)
	}

	disabled = func() []string { return nil }
	state3 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}, {Role: types.RoleUser, Content: "q3"}})
	if err := h.OnStart(ctx, state3); err != nil {
		t.Fatal(err)
	}
	change3 := state3.Messages[1].Content
	if !strings.Contains(change3, "启用技能 pdf：PDF 处理") || !strings.Contains(availableLine(change3, "available_skills:"), "pdf") {
		t.Fatalf("enable round wrong: %q", change3)
	}
}

/* 旧格式基线（V<2）视为未建：静默重建为 V2，不把存量状态误报成变更。 */
func TestRemindLegacySnapshotRebuild(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	_ = fsys.Write(ctx, "memory/skills/pdf/SKILL.md", []byte("---\nname: pdf---\n步骤"))
	store := NewStore(fsys, "t1")
	store.SetResSnap(&ResSnapshot{V: 1, Skills: []string{"pdf"}})
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, nil, func() []string { return []string{"pdf"} }, nil, nil)
	state := newTestState([]types.Message{{Role: types.RoleUser, Content: "q"}})
	if err := h.OnStart(ctx, state); err != nil {
		t.Fatal(err)
	}
	for _, m := range state.Messages {
		if strings.Contains(m.Content, "<"+ResChangeTag+">") {
			t.Fatalf("legacy snapshot must rebuild silently, got change: %q", m.Content)
		}
	}
	snap := store.ResSnap()
	if snap.V != resSnapV || len(snap.SkillsOff) != 1 || snap.SkillsOff[0] != "pdf" {
		t.Fatalf("rebuilt baseline wrong: %+v", snap)
	}
}

/* 模型切换进 resource_change：轮间换模型（brief 变化）→ 条目「切换模型到 …」。 */
func TestRemindModelSwitchChange(t *testing.T) {
	ctx := context.Background()
	fsys := memFS{}
	store := NewStore(fsys, "t1")
	brief := "m-a（支持视觉）"
	h := NewRemind(fsys, store, func() int { return 0 }, 1000, nil, nil, nil, nil)
	h.SetModelBrief(func() string { return brief })
	state1 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}})
	if err := h.OnStart(ctx, state1); err != nil {
		t.Fatal(err)
	} // 首轮建基线（含模型）

	brief = "m-b（不支持视觉）"
	state2 := newTestState([]types.Message{{Role: types.RoleUser, Content: "q1"}, {Role: types.RoleUser, Content: "q2"}})
	if err := h.OnStart(ctx, state2); err != nil {
		t.Fatal(err)
	}
	change := state2.Messages[1].Content
	if !strings.Contains(change, "切换模型到 m-b（不支持视觉）") {
		t.Fatalf("model switch change missing: %q", change)
	}
}

/* availableLine 取 resource_change 文本里以 prefix 开头的可用清单行（找不到返回空串）。 */
func availableLine(content, prefix string) string {
	for _, l := range strings.Split(content, "\n") {
		if strings.HasPrefix(l, prefix) {
			return l
		}
	}
	return ""
}
