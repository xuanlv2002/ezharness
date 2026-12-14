//go:build windows

package service

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"ezharness/core/internal/cua"
	"ezharness/core/internal/tools"
)

/*
TestManualPaint 真实桌面冒烟（默认跳过）：EZ_PAINT_MANUAL=1 时启动画图，
验证 mouse_down → 多段 mouse_move → mouse_up 在画布上画线，回执给出像素变化。
*/
func TestManualPaint(t *testing.T) {
	if os.Getenv("EZ_PAINT_MANUAL") == "" {
		t.Skip("set EZ_PAINT_MANUAL=1 to run paint smoke")
	}
	cmd := exec.Command("mspaint.exe")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mspaint: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	s := NewCuaService("C:/Users/guy/AppData/Roaming/ezharness/data/workspace/tasks/20261215-cua-gaps/paint")
	app := "mspaint.exe"
	run := func(req tools.CuaRequest) string {
		req.App = app
		out, err := s.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		t.Logf("[%s] %s", req.Action, out)
		return out
	}
	run(tools.CuaRequest{Action: "wait_for", Condition: "window", TimeoutMs: 15000, Background: true})
	time.Sleep(500 * time.Millisecond)
	run(tools.CuaRequest{Action: "activate"})
	run(tools.CuaRequest{Action: "wait_for", Condition: "stable", TimeoutMs: 10000, Background: true})
	w, err := cua.FindWindow(app, "")
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	t.Logf("window %s %dx%d", w.Title, w.Width, w.Height)
	elems := run(tools.CuaRequest{Action: "elements", Max: 20, Background: true})
	if !strings.Contains(elems, "role") {
		t.Fatalf("elements: %s", elems)
	}
	// 画布中下部画一条折线（避开顶部工具栏与左侧面板）
	y0 := w.Height * 6 / 10
	x0 := w.Width / 3
	out := run(tools.CuaRequest{Action: "mouse_down", X: x0, Y: y0, Background: false})
	t.Logf("down: %s", out)
	run(tools.CuaRequest{Action: "mouse_move", X2: x0 + 200, Y2: y0 + 80, Steps: 12, DurationMs: 300, Background: false})
	out = run(tools.CuaRequest{Action: "mouse_move", X2: x0 + 400, Y2: y0, Steps: 12, DurationMs: 300, Background: false})
	run(tools.CuaRequest{Action: "mouse_up", X: x0 + 400, Y: y0, Background: false})
	time.Sleep(300 * time.Millisecond)
	run(tools.CuaRequest{Action: "screenshot", Note: "看画布上是否画出一条折线", Background: true})
}
