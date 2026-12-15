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

/* TestComputerDispatch：computer 动作分派（接管态由 CuaGate 前置拦截）；active/cancel 内置返回；新参数透传；缺 app 报错。 */
func TestComputerDispatch(t *testing.T) {
	f := &fakeCua{}
	computer := Computer(f)[0]

	if out := invoke(t, computer, `{"action":"list_windows"}`); !strings.Contains(out, "notepad.exe") {
		t.Fatalf("list_windows = %q", out)
	}
	if out := invoke(t, computer, `{"action":"active","reason":"打开记事本"}`); !strings.Contains(out, "已接管电脑") {
		t.Fatalf("active = %q", out)
	}
	if out := invoke(t, computer, `{"action":"cancel"}`); !strings.Contains(out, "已结束电脑接管") {
		t.Fatalf("cancel = %q", out)
	}
	if out := invoke(t, computer, `{"action":"click","app":"NotePad.exe","x":1,"y":1}`); out != "done:click" || f.last().App != "notepad.exe" {
		t.Fatalf("click = %q req=%+v", out, f.last())
	}
	if out := invoke(t, computer, `{"action":"screenshot","app":"notepad.exe","note":"看"}`); out != "done:screenshot" || f.last().Action != "screenshot" {
		t.Fatalf("screenshot => %q", out)
	}
	if out := invoke(t, computer, `{"action":"screenshot","note":"整屏"}`); out != "done:screenshot" || f.last().App != "" {
		t.Fatalf("整屏 screenshot 应允许无 app: %q", out)
	}
	invoke(t, computer, `{"action":"click","app":"notepad.exe","role":"Button","name":"保存"}`)
	if r := f.last(); r.Role != "Button" || r.Name != "保存" {
		t.Fatalf("role/name not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"drag","app":"mspaint.exe","x":1,"y":2,"x2":30,"y2":40,"steps":20,"duration_ms":300}`)
	if r := f.last(); r.Steps != 20 || r.DurationMs != 300 || r.X2 != 30 {
		t.Fatalf("drag not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"wait_for","app":"notepad.exe","condition":"element","role":"Button","name":"确定","timeout_ms":3000}`)
	if r := f.last(); r.Condition != "element" || r.TimeoutMs != 3000 {
		t.Fatalf("wait_for not passed: %+v", r)
	}
	invoke(t, computer, `{"action":"clipboard_set","text":"你好"}`)
	if r := f.last(); r.Action != "clipboard_set" || r.Text != "你好" {
		t.Fatalf("clipboard_set 应允许无 app: %+v", r)
	}
	invoke(t, computer, `{"action":"ocr","app":"notepad.exe","lang":"zh-Hans-CN"}`)
	if r := f.last(); r.Lang != "zh-Hans-CN" {
		t.Fatalf("ocr lang not passed: %+v", r)
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"click","x":1,"y":1}`)); err == nil {
		t.Fatal("缺 app 应报错")
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"elements"}`)); err == nil {
		t.Fatal("elements 缺 app 应报错")
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"bogus","app":"notepad.exe"}`)); err == nil {
		t.Fatal("未知 action 应报错")
	}
	for _, a := range []string{"active", "cancel", "screenshot", "clipboard_set", "elements", "wait_for", "ocr"} {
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
