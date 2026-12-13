package hooks

import (
	"context"
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/types"
)

/* 卸载摘要要给出「grep 定位再分段读」的用法，而不是只说 read_file 整篇回读。 */
func TestOffloadHintAppendsGrepAdvice(t *testing.T) {
	h := NewOffloadHint()
	res := &types.ToolResult{Name: "terminal", Content: "[输出共 90000 字节，已卸载到 /tmp/x.txt，可用文件工具按需读取]"}
	if err := h.OnToolEnd(context.Background(), nil, res); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "grep -n") {
		t.Fatalf("应追加 grep 定位提示：%q", res.Content)
	}
	/* 幂等：再跑一次不重复追加 */
	once := res.Content
	_ = h.OnToolEnd(context.Background(), nil, res)
	if res.Content != once {
		t.Fatalf("重复追加了：%q", res.Content)
	}
}

/* 未卸载的结果不动；已有同类建议也不动。 */
func TestOffloadHintSkips(t *testing.T) {
	h := NewOffloadHint()
	small := &types.ToolResult{Name: "terminal", Content: "hello"}
	_ = h.OnToolEnd(context.Background(), nil, small)
	if small.Content != "hello" {
		t.Fatalf("小结果不该改：%q", small.Content)
	}
	tagged := &types.ToolResult{Name: "grep", Content: "已卸载到 /tmp/y.txt；用 grep -n 定位"}
	_ = h.OnToolEnd(context.Background(), nil, tagged)
	if strings.Count(tagged.Content, "grep -n") != 1 {
		t.Fatalf("已有建议时不该重复：%q", tagged.Content)
	}
}
