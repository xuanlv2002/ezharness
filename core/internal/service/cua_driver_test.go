//go:build windows

package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ezharness/core/internal/tools"
)

/*
TestCuaDriver 按外部 JSON 脚本逐步驱动 CuaService.Do（默认跳过，EZ_CUA_SCRIPT 指向脚本文件）。

脚本格式：{"steps":[{ "action":"click","app":"sldworks.exe","x":1,"y":2,... }, ...]}
另支持 {"action":"sleep","ms":500} 与 {"action":"list_windows"}。
每一步打印结果（失败不中断），用于多轮交互式试探。
*/
func TestCuaDriver(t *testing.T) {
	scriptPath := os.Getenv("EZ_CUA_SCRIPT")
	if scriptPath == "" {
		t.Skip("set EZ_CUA_SCRIPT to a json script")
	}
	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	var doc struct {
		WorkDir string            `json:"workDir"`
		Steps   []json.RawMessage `json:"steps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse script: %v", err)
	}
	workDir := doc.WorkDir
	if workDir == "" {
		workDir = filepath.Join(os.Getenv("TEMP"), "ez-cua-driver")
	}
	s := NewCuaService(workDir)
	s.SetVisionProbe(func() bool { return false })

	for i, st := range doc.Steps {
		var m map[string]any
		_ = json.Unmarshal(st, &m)
		act, _ := m["action"].(string)
		if act == "list_windows" {
			out, err := s.ListWindows()
			if err != nil {
				t.Fatalf("list_windows: %v", err)
			}
			t.Logf("[%02d] list_windows: %s", i, out)
			continue
		}
		if act == "sleep" {
			ms := 500
			if v, ok := m["ms"].(float64); ok {
				ms = int(v)
			}
			time.Sleep(time.Duration(ms) * time.Millisecond)
			t.Logf("[%02d] sleep %dms", i, ms)
			continue
		}
		var req tools.CuaRequest
		if err := json.Unmarshal(st, &req); err != nil {
			t.Logf("[%02d] bad step: %v", i, err)
			continue
		}
		if _, has := m["background"]; !has {
			req.Background = true
		}
		t0 := time.Now()
		out, err := s.Do(req)
		dur := time.Since(t0).Milliseconds()
		if err != nil {
			t.Logf("[%02d] %s ERROR (%dms): %v", i, req.Action, dur, err)
			continue
		}
		if len(out) > 1200 {
			out = out[:1200] + "…"
		}
		t.Logf("[%02d] %s OK (%dms): %s", i, req.Action, dur, strings.TrimSpace(out))
	}
	_ = fmt.Sprint()
}
