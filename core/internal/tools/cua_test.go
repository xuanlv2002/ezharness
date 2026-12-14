package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type fakeCua struct {
	unsupported bool
	calls       []CuaRequest
}

func (f *fakeCua) Supported() bool { return !f.unsupported }
func (f *fakeCua) ListWindows() (string, error) {
	return `[{"app":"notepad.exe","title":"无标题 - 记事本"}]`, nil
}
func (f *fakeCua) Do(req CuaRequest) (string, error) {
	f.calls = append(f.calls, req)
	return "done:" + req.Action, nil
}

func (f *fakeCua) last() CuaRequest {
	if len(f.calls) == 0 {
		return CuaRequest{}
	}
	return f.calls[len(f.calls)-1]
}

func invoke(t *testing.T, tool interface {
	Invoke(context.Context, json.RawMessage) (string, error)
}, args string) string {
	t.Helper()
	out, err := tool.Invoke(context.Background(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("Invoke(%s): %v", args, err)
	}
	return out
}

/*
TestComputerDispatch：computer 工具动作分派（权限由 cuagate hook 前置拦截，
工具本身不再判权限）；应用名归一；背景默认值；新参数透传；缺 app 报错。
*/
func TestComputerDispatch(t *testing.T) {
	f := &fakeCua{}
	tools := Computer(f)
	if len(tools) != 1 {
		t.Fatalf("expect 1 tool, got %d", len(tools))
	}
	computer := tools[0]

	if out := invoke(t, computer, `{"action":"list_windows"}`); !strings.Contains(out, "notepad.exe") {
		t.Fatalf("list_windows = %q", out)
	}
	if out := invoke(t, computer, `{"action":"click","app":"NotePad.exe","x":1,"y":1}`); out != "done:click" || f.last().App != "notepad.exe" {
		t.Fatalf("click = %q req=%+v", out, f.last())
	}
	// background 默认 true（后台操作）；显式 false 透传前台
	if f.last().Background != true {
		t.Fatalf("default background should be true, got %v", f.last().Background)
	}
	if out := invoke(t, computer, `{"action":"screenshot","app":"notepad.exe","note":"看","background":false}`); out != "done:screenshot" || f.last().Background != false {
		t.Fatalf("screenshot background=false => %q bg=%v", out, f.last().Background)
	}
	// 新参数透传：元素定位 / 拖拽步数 / 条件等待 / OCR
	invoke(t, computer, `{"action":"click","app":"notepad.exe","role":"Button","name":"保存"}`)
	if r := f.last(); r.Role != "Button" || r.Name != "保存" {
		t.Fatalf("role/name not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"drag","app":"mspaint.exe","x":1,"y":2,"x2":30,"y2":40,"steps":20,"duration_ms":300}`)
	if r := f.last(); r.Steps != 20 || r.DurationMs != 300 || r.X2 != 30 {
		t.Fatalf("drag steps not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"mouse_move","app":"mspaint.exe","x2":9,"y2":9}`)
	if r := f.last(); r.Action != "mouse_move" || r.X2 != 9 {
		t.Fatalf("mouse_move not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"wait_for","app":"notepad.exe","condition":"element","role":"Button","name":"确定","timeout_ms":3000}`)
	if r := f.last(); r.Condition != "element" || r.TimeoutMs != 3000 {
		t.Fatalf("wait_for not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"clipboard_set","text":"你好"}`)
	if r := f.last(); r.Action != "clipboard_set" || r.Text != "你好" {
		t.Fatalf("clipboard_set 应允许无 app: %+v", r)
	}
	invoke(t, computer, `{"action":"screen","note":"全屏"}`)
	if r := f.last(); r.Action != "screen" || r.Note != "全屏" {
		t.Fatalf("screen 应允许无 app: %+v", r)
	}
	invoke(t, computer, `{"action":"ocr","app":"notepad.exe","lang":"zh-Hans-CN"}`)
	if r := f.last(); r.Lang != "zh-Hans-CN" {
		t.Fatalf("ocr lang not passed: %+v", r)
	}
	// 缺 app 报错（clipboard 例外）
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"click","x":1,"y":1}`)); err == nil {
		t.Fatal("缺 app 应报错")
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"elements"}`)); err == nil {
		t.Fatal("elements 缺 app 应报错")
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"bogus","app":"notepad.exe"}`)); err == nil {
		t.Fatal("未知 action 应报错")
	}
	// ComputerActions 覆盖全部新动作
	for _, a := range []string{"hover", "mouse_down", "mouse_move", "mouse_up", "clipboard_get", "clipboard_set", "elements", "wait_for", "ocr", "screen"} {
		found := false
		for _, x := range ComputerActions {
			if x == a {
				found = true
			}
		}
		if !found {
			t.Errorf("ComputerActions 缺 %s", a)
		}
	}
}

/* TestComputerUnsupported：平台不支持时返回「当前不支持 compute use」而非错误。 */
func TestComputerUnsupported(t *testing.T) {
	f := &fakeCua{unsupported: true}
	computer := Computer(f)[0]
	for _, args := range []string{
		`{"action":"list_windows"}`,
		`{"action":"click","app":"notepad.exe","x":1,"y":1}`,
	} {
		out, err := computer.Invoke(context.Background(), json.RawMessage(args))
		if err != nil || !strings.Contains(out, "当前不支持 compute use") || len(f.calls) != 0 {
			t.Fatalf("%s => %q err=%v calls=%d", args, out, err, len(f.calls))
		}
	}
}

/* TestCuaAppInList：应用名匹配忽略大小写与 .exe 后缀。 */
func TestCuaAppInList(t *testing.T) {
	list := []string{"notepad.exe", "mspaint"}
	for _, app := range []string{"notepad", "Notepad.EXE", "MSPAINT.exe", " mspaint "} {
		if !CuaAppInList(app, list) {
			t.Errorf("%q should match", app)
		}
	}
	for _, app := range []string{"", "wechat.exe", "notepad2.exe"} {
		if CuaAppInList(app, list) {
			t.Errorf("%q should not match", app)
		}
	}
}
