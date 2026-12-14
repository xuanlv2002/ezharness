package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ezharness/core/internal/hooks"
)

type fakeCua struct {
	clicked int
	lastApp string
}

func (f *fakeCua) Supported() bool { return true }
func (f *fakeCua) ListWindows() (string, error) {
	return `[{"app":"notepad.exe","title":"无标题 - 记事本"}]`, nil
}
func (f *fakeCua) Activate(app, window string) (string, error) { return "ok", nil }
func (f *fakeCua) Screenshot(app, window, note string) (string, error) {
	return "shot", nil
}
func (f *fakeCua) Click(app, window string, x, y int, button string, count int) (string, error) {
	f.clicked++
	f.lastApp = app
	return "clicked", nil
}
func (f *fakeCua) Drag(app, window string, x1, y1, x2, y2 int, button string) (string, error) {
	return "dragged", nil
}
func (f *fakeCua) Scroll(app, window string, x, y, amount int) (string, error) { return "scrolled", nil }
func (f *fakeCua) Type(app, window, text string) (string, error)                { return "typed", nil }
func (f *fakeCua) Key(app, window, keys string) (string, error)                 { return "keyed", nil }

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
TestComputerGate：电脑操作会话绑定权限——未开总开关被拦、应用不在白名单
被拦、全局白名单或本会话已授权放行；list_windows 恒放行。
*/
func TestComputerGate(t *testing.T) {
	f := &fakeCua{}
	var prefs hooks.Prefs
	allowed := []string{"notepad.exe"}
	var granted string
	tools := Computer(f, func() hooks.Prefs { return prefs }, func() []string { return allowed }, func() bool { return true },
		func(app string) (string, error) { granted = app; return "granted " + app, nil })
	computer, request := tools[0], tools[1]

	// list_windows 无需权限
	if out := invoke(t, computer, `{"action":"list_windows"}`); !strings.Contains(out, "notepad.exe") {
		t.Fatalf("list_windows = %q", out)
	}
	if f.clicked != 0 {
		t.Fatal("list_windows 不应触发操作")
	}

	// 总开关关闭：被拦，提示去申请
	out := invoke(t, computer, `{"action":"click","app":"notepad.exe","x":1,"y":1}`)
	if !strings.Contains(out, "⛔") || !strings.Contains(out, hooks.CuaRequestToolName) || f.clicked != 0 {
		t.Fatalf("未开总开关应被拦: %q clicked=%d", out, f.clicked)
	}

	// 总开关开、白名单内：放行
	prefs.ComputerUse = true
	if out := invoke(t, computer, `{"action":"click","app":"NotePad.exe","x":1,"y":1}`); out != "clicked" || f.clicked != 1 || f.lastApp != "notepad.exe" {
		t.Fatalf("白名单内应放行: %q clicked=%d app=%q", out, f.clicked, f.lastApp)
	}

	// 总开关开、应用不在白名单：被拦
	out = invoke(t, computer, `{"action":"click","app":"wechat.exe","x":1,"y":1}`)
	if !strings.Contains(out, "⛔") || !strings.Contains(out, "wechat.exe") || f.clicked != 1 {
		t.Fatalf("白名单外应被拦: %q clicked=%d", out, f.clicked)
	}

	// 本会话已授权后放行
	prefs.CuaApps = []string{"wechat.exe"}
	if out := invoke(t, computer, `{"action":"click","app":"wechat.exe","x":1,"y":1}`); out != "clicked" || f.clicked != 2 {
		t.Fatalf("本会话已授权应放行: %q clicked=%d", out, f.clicked)
	}

	// 申请工具：归一应用名后走 grant，缺 purpose 报错
	if out := invoke(t, request, `{"app":" WeChat.exe ","purpose":"发消息"}`); out != "granted wechat.exe" || granted != "wechat.exe" {
		t.Fatalf("request grant = %q granted=%q", out, granted)
	}
	if _, err := request.Invoke(context.Background(), json.RawMessage(`{"app":"wechat.exe"}`)); err == nil {
		t.Fatal("缺 purpose 应报错")
	}
}

/* TestComputerModelUnsupported：主模型未启用电脑操作能力时，两个工具都返回
「当前不支持 compute use」而不弹确认卡/不操作。 */
func TestComputerModelUnsupported(t *testing.T) {
	f := &fakeCua{}
	prefs := hooks.Prefs{ComputerUse: true}
	granted := false
	tools := Computer(f, func() hooks.Prefs { return prefs }, func() []string { return []string{"notepad.exe"} }, func() bool { return false },
		func(app string) (string, error) { granted = true; return "granted", nil })
	for i, args := range []string{
		`{"action":"list_windows"}`,
		`{"action":"click","app":"notepad.exe","x":1,"y":1}`,
	} {
		out, err := tools[0].Invoke(context.Background(), json.RawMessage(args))
		if err != nil || !strings.Contains(out, "当前不支持 compute use") || f.clicked != 0 {
			t.Fatalf("computer[%d] = %q err=%v clicked=%d", i, out, err, f.clicked)
		}
	}
	out, err := tools[1].Invoke(context.Background(), json.RawMessage(`{"app":"notepad.exe","purpose":"写笔记"}`))
	if err != nil || !strings.Contains(out, "当前不支持 compute use") || granted {
		t.Fatalf("request = %q err=%v granted=%v", out, err, granted)
	}
}
