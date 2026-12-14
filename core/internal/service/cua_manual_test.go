//go:build windows

package service

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"ezharness/core/internal/tools"
)

/*
TestManualCuaFlow 是真实桌面冒烟（默认跳过）：EZ_CUA_MANUAL=1 时启动记事本，
依次验证新动作：wait_for、elements、type（后台无效自动切前台回执）、
mouse_down/move/up、hover、clipboard_set/get、ocr、截图。
*/
func TestManualCuaFlow(t *testing.T) {
	if os.Getenv("EZ_CUA_MANUAL") == "" {
		t.Skip("set EZ_CUA_MANUAL=1 to run desktop smoke")
	}
	cmd := exec.Command("notepad.exe")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start notepad: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	s := NewCuaService(t.TempDir())
	s.SetVisionProbe(func() bool { return false })
	app := "notepad.exe"
	run := func(req tools.CuaRequest) string {
		req.App = app
		out, err := s.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		t.Logf("[%s] %s", req.Action, out)
		return out
	}
	run(tools.CuaRequest{Action: "wait_for", Condition: "window", TimeoutMs: 8000, Background: true})
	run(tools.CuaRequest{Action: "activate"})
	// 等窗口绘制稳定
	out := run(tools.CuaRequest{Action: "wait_for", Condition: "stable", TimeoutMs: 8000, Background: true})
	if !strings.Contains(out, "条件满足") {
		t.Fatalf("stable: %s", out)
	}
	elems := run(tools.CuaRequest{Action: "elements", Max: 30, Background: true})
	if !strings.Contains(elems, "UIA 元素") {
		t.Fatalf("elements: %s", elems)
	}
	// 后台输入（Win11 记事本 WinUI 自绘，预期自动切前台重试）
	out = run(tools.CuaRequest{Action: "type", Text: "hello 你好\nezharness", Background: true})
	if !strings.Contains(out, "回执") {
		t.Fatalf("type no receipt: %s", out)
	}
	// 鼠标原子动作（前台）
	run(tools.CuaRequest{Action: "activate"})
	run(tools.CuaRequest{Action: "mouse_down", X: 200, Y: 200, Button: "left", Background: false})
	run(tools.CuaRequest{Action: "mouse_move", X2: 320, Y2: 240, Button: "left", Steps: 6, DurationMs: 120, Background: false})
	run(tools.CuaRequest{Action: "mouse_up", X: 320, Y: 240, Button: "left", Background: false})
	run(tools.CuaRequest{Action: "hover", X: 50, Y: 60, Background: true})
	run(tools.CuaRequest{Action: "clipboard_set", Text: "剪贴板往返测试-abc"})
	got := run(tools.CuaRequest{Action: "clipboard_get"})
	if !strings.Contains(got, "剪贴板往返测试-abc") {
		t.Fatalf("clipboard_get: %s", got)
	}
	out = run(tools.CuaRequest{Action: "ocr", Background: true})
	if !strings.Contains(out, "OCR") {
		t.Fatalf("ocr: %s", out)
	}
	out = run(tools.CuaRequest{Action: "screenshot", Note: "确认输入", Background: true})
	if !strings.Contains(out, "截图") {
		t.Fatalf("screenshot: %s", out)
	}
	time.Sleep(100 * time.Millisecond)
}
