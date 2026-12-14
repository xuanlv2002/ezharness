package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type fakeCua struct {
	unsupported bool
	clicked     int
	lastApp     string
	lastBg      bool
}

func (f *fakeCua) Supported() bool { return !f.unsupported }
func (f *fakeCua) ListWindows() (string, error) {
	return `[{"app":"notepad.exe","title":"无标题 - 记事本"}]`, nil
}
func (f *fakeCua) Activate(app, window string) (string, error) { return "ok", nil }
func (f *fakeCua) Screenshot(app, window, note string, background bool) (string, error) {
	f.lastBg = background
	return "shot", nil
}
func (f *fakeCua) Click(app, window string, x, y int, button string, count int, background bool) (string, error) {
	f.clicked++
	f.lastApp = app
	f.lastBg = background
	return "clicked", nil
}
func (f *fakeCua) Drag(app, window string, x1, y1, x2, y2 int, button string, background bool) (string, error) {
	return "dragged", nil
}
func (f *fakeCua) Scroll(app, window string, x, y, amount int, background bool) (string, error) {
	return "scrolled", nil
}
func (f *fakeCua) Type(app, window, text string, background bool) (string, error) {
	return "typed", nil
}
func (f *fakeCua) Key(app, window, keys string, background bool) (string, error) { return "keyed", nil }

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
工具本身不再判权限）；应用名归一；缺 app 报错。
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
	if out := invoke(t, computer, `{"action":"click","app":"NotePad.exe","x":1,"y":1}`); out != "clicked" || f.clicked != 1 || f.lastApp != "notepad.exe" {
		t.Fatalf("click = %q clicked=%d app=%q", out, f.clicked, f.lastApp)
	}
	// background 默认 true（后台操作）；显式 false 透传前台
	if f.lastBg != true {
		t.Fatalf("default background should be true, got %v", f.lastBg)
	}
	if out := invoke(t, computer, `{"action":"screenshot","app":"notepad.exe","note":"看","background":false}`); out != "shot" || f.lastBg != false {
		t.Fatalf("screenshot background=false => %q lastBg=%v", out, f.lastBg)
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"click","x":1,"y":1}`)); err == nil {
		t.Fatal("缺 app 应报错")
	}
	if _, err := computer.Invoke(context.Background(), json.RawMessage(`{"action":"bogus","app":"notepad.exe"}`)); err == nil {
		t.Fatal("未知 action 应报错")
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
		if err != nil || !strings.Contains(out, "当前不支持 compute use") || f.clicked != 0 {
			t.Fatalf("%s => %q err=%v clicked=%d", args, out, err, f.clicked)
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
