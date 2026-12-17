package service

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/xuanlv2002/ezloop/ext/fs"
	"github.com/xuanlv2002/ezloop/ext/hook/filetools"
	"github.com/xuanlv2002/ezloop/types"
)

/*
图片标记的两段语义必须分得开（跨仓契约）。

  - image_loading：工具结果里的请求标记，此刻没有图片数据
  - image_loaded：转换出的 user 消息，Images 携 base64

两者以前共用 image_loaded，模型看到工具结果里的标记就以为自己拿到了图。
这里从 ezharness 侧锁住转换结果——ezloop 那边的实现若改回来，这个测试会红。
*/
func TestImageLoadingConvertsToImageLoadedMessage(t *testing.T) {
	dir := t.TempDir()
	png, _ := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err := os.WriteFile(filepath.Join(dir, "a.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	h := filetools.New(fs.NewLocal(dir))

	state := &types.LoopState{Messages: []types.Message{
		{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c1", Name: "read_file"}}},
		{Role: types.RoleTool, ToolCallID: "c1", Content: `<image_loading path="/a.png" note="看图目的"/>`},
	}}
	if err := h.OnLoop(context.Background(), state); err != nil {
		t.Fatalf("onloop: %v", err)
	}
	if len(state.Messages) != 3 {
		t.Fatalf("应插入一条图片消息，got %d", len(state.Messages))
	}
	// 工具结果保持请求标记不动（历史里保留原样）
	if !strings.Contains(state.Messages[1].Content, "<image_loading") {
		t.Errorf("工具结果应保持 image_loading: %q", state.Messages[1].Content)
	}
	msg := state.Messages[2]
	if !strings.HasPrefix(msg.Content, "<image_loaded>") {
		t.Errorf("图片消息应是 image_loaded: %q", msg.Content)
	}
	if strings.Contains(msg.Content, "image_loading") {
		t.Errorf("图片消息里不该残留 image_loading: %q", msg.Content)
	}
	if len(msg.Images) != 1 {
		t.Fatalf("应带 1 张图，got %d", len(msg.Images))
	}
	if !strings.Contains(msg.Content, "看图目的") {
		t.Errorf("note 应被带到图片消息: %q", msg.Content)
	}
}

/*
加载失败时标记改写成说明，不插图。

留着原标记的话模型会以为自己看到了图，然后凭空描述——恢复旧会话时最典型
（标记在历史里、附件已清理）。
*/
func TestImageLoadingFailureRewritesMarker(t *testing.T) {
	h := filetools.New(fs.NewLocal(t.TempDir()))
	state := &types.LoopState{Messages: []types.Message{
		{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "c1", Name: "read_file"}}},
		{Role: types.RoleTool, ToolCallID: "c1", Content: `<image_loading path="/nope.png"/>`},
	}}
	if err := h.OnLoop(context.Background(), state); err != nil {
		t.Fatalf("onloop: %v", err)
	}
	if len(state.Messages) != 2 {
		t.Fatalf("失败不该插入图片消息，got %d", len(state.Messages))
	}
	got := state.Messages[1].Content
	if !strings.Contains(got, `error="`) {
		t.Errorf("应改写为带 error 的说明: %q", got)
	}
	if !strings.Contains(got, "/nope.png") {
		t.Errorf("改写后应保留路径: %q", got)
	}
}

/*
浏览器截图给的是 image_loading（请求），不是 image_loaded。

截图工具的返回值会被 filetools 的 OnLoop 转换；如果这里写成 image_loaded，
转换不会发生（imageMarkRe 只认 image_loading），模型就永远拿不到图。
*/
func TestBrowserScreenshotEmitsImageLoading(t *testing.T) {
	src, err := os.ReadFile("browser.go")
	if err != nil {
		t.Fatalf("read browser.go: %v", err)
	}
	code := string(src)
	if strings.Contains(code, `<image_loaded path=`) {
		t.Error("browser.go 仍产出 image_loaded 请求标记——应改为 image_loading，否则 OnLoop 不会转换")
	}
	if !strings.Contains(code, `imageLoadTag`) {
		t.Error("browser.go 应通过拼装 imageLoadTag 产出 image_loading 请求标记")
	}
	/* 源码里不能出现完整的 `<image_loading path="` 字面量：模型 read_file 读本文件时，
	   工具结果里的模板源码会被 OnLoop 的 image_loading 正则误当成真的请求，
	   凭空多出图片加载行（幽灵图）。 */
	if strings.Contains(code, `<image_loading path="`) {
		t.Error("browser.go 源码里不应出现完整开头标记字面量，否则读源码会被误认成图片请求")
	}
}

/*
imageLoadingMarker 的格式必须匹配 ezloop OnLoop 的正则（只认 path 与可选的 note
两个属性；写成其他属性整条标记不匹配，模型拿不到图）。
browser_action screenshot 与 computer screenshot 共用本函数。
*/
func TestImageLoadingMarkerFormat(t *testing.T) {
	re := regexp.MustCompile(`<image_loading path="([^"]*)"(?: note="([^"]*)")?\s*/>`)
	for _, c := range []struct{ path, note string }{
		{"C:/a/b.png", "确认画面"},
		{"C:/a/b.png", ""},
	} {
		m := imageLoadingMarker(c.path, c.note)
		sub := re.FindStringSubmatch(m)
		if sub == nil {
			t.Fatalf("标记格式不被 OnLoop 正则接受: %s", m)
		}
		if sub[1] != c.path || sub[2] != c.note {
			t.Fatalf("解析不对: %v want path=%q note=%q", sub, c.path, c.note)
		}
	}
	if strings.Contains(imageLoadingMarker("C:/a.png", "x"), "error=") {
		t.Error("image_loading 标记不应带 error 属性")
	}
	// cua 截图也要走同一个标记函数
	src, err := os.ReadFile("cua.go")
	if err != nil {
		t.Fatalf("read cua.go: %v", err)
	}
	if !strings.Contains(string(src), "imageLoadingMarker(") {
		t.Error("cua.go 应通过 imageLoadingMarker 产出截图标记")
	}
	if !strings.Contains(string(src), "imageLoadingMarker(path, note)") {
		t.Error("cua.go 应调用 imageLoadingMarker")
	}
}
