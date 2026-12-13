package hooks

import (
	"context"
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/ext/fs"
	"github.com/xuanlv2002/ezloop/types"
)

/*
卸载提示里的路径必须是绝对路径且可直接喂给 read_file。

曾经给的是相对路径（.ezloop/offload/x.txt）：fsys 能按工作目录解析，
但模型拿到后传给 read_file（要求绝对路径）会报文件不存在——模型看着提示
却读不到，只能自己猜路径。数据目录带空格时（macOS 的 Application Support）
更是一定失败。
*/
func TestGuardHintUsesAbsolutePath(t *testing.T) {
	dataDir := t.TempDir()
	g := NewGuard(fs.NewLocal(t.TempDir()), 1000, dataDir)
	state := &types.LoopState{LastResponse: &types.ModelResponse{
		Usage: types.Usage{PromptTokens: 990, CompletionTokens: 5},
	}}
	res := &types.ToolResult{Name: "grep", Content: strings.Repeat("x", 4000)}
	if err := g.OnToolEnd(context.Background(), state, res); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, dataDir) {
		t.Fatalf("提示里应含数据目录的绝对路径 %q，实际：%s", dataDir, tailOf(res.Content))
	}
	if strings.Contains(res.Content, "已卸载到 .ezloop") {
		t.Fatal("提示里不能出现相对路径")
	}
	// 明确告诉模型这是 path 字段，便于照抄
	if !strings.Contains(res.Content, "path: ") {
		t.Fatalf("提示应显式给出 path 供照抄：%s", tailOf(res.Content))
	}
}

/* 提示里要说明「先 grep 定位、再按 offset/limit 分段读」，避免模型整文件回放又撑爆上下文。 */
func TestGuardHintAdvisesPaging(t *testing.T) {
	g := NewGuard(fs.NewLocal(t.TempDir()), 1000, t.TempDir())
	state := &types.LoopState{LastResponse: &types.ModelResponse{
		Usage: types.Usage{PromptTokens: 990, CompletionTokens: 5},
	}}
	res := &types.ToolResult{Name: "grep", Content: strings.Repeat("y", 3000)}
	_ = g.OnToolEnd(context.Background(), state, res)
	if !strings.Contains(res.Content, "offset") || !strings.Contains(res.Content, "grep -n") ||
		!strings.Contains(res.Content, "不必整篇回读") {
		t.Fatalf("应提示先 grep 定位再分段读：%s", tailOf(res.Content))
	}
}

/* 未超预算的结果不卸载。 */
func TestGuardKeepsSmallResults(t *testing.T) {
	g := NewGuard(fs.NewLocal(t.TempDir()), 100000, t.TempDir())
	res := &types.ToolResult{Name: "grep", Content: "small"}
	_ = g.OnToolEnd(context.Background(), &types.LoopState{}, res)
	if res.Content != "small" {
		t.Fatalf("小结果不该被卸载: %q", res.Content)
	}
}

func tailOf(s string) string {
	if len(s) > 200 {
		return "…" + s[len(s)-200:]
	}
	return s
}
