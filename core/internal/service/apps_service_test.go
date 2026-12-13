package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ezharness/core/internal/domain"
	"ezharness/core/internal/osfs"
)

/* fakeTerm 记录 Launch/Close 的入参并按需回放会话清单（不起真 PTY）。 */
type fakeTerm struct {
	calls    []launchCall
	closed   []string
	sessions []TermInfo
}

type launchCall struct{ Dir, Name, Desc, Origin, Command string }

func (f *fakeTerm) Launch(dir, name, desc, origin, command string) (*TermInfo, error) {
	f.calls = append(f.calls, launchCall{dir, name, desc, origin, command})
	info := TermInfo{ID: "t1", Name: name, Desc: desc, Origin: origin}
	f.sessions = append(f.sessions, info)
	return &info, nil
}

func (f *fakeTerm) List() []TermInfo { return f.sessions }

func (f *fakeTerm) Close(id string) {
	f.closed = append(f.closed, id)
	f.sessions = slices.DeleteFunc(f.sessions, func(t TermInfo) bool { return t.ID == id })
}

/* makeApp 造一个应用目录：app.quick 声明 + entry 前端。 */
func makeApp(t *testing.T, name, spec, entry, html string) {
	t.Helper()
	dir := filepath.Join("apps", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.quick"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	if entry != "" {
		if err := os.WriteFile(filepath.Join(dir, entry), []byte(html), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

/* 扫描：只有含 app.quick 的目录算应用；标题按 声明 > 入口 <title> > 目录名 回落。 */
func TestAppsList(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll("apps", 0o755)

	makeApp(t, "plain", `{"title":"纯前端"}`, "index.html", "<html><title>页面标题</title></html>")
	makeApp(t, "svc", `{"backend":"python probe.py"}`, "index.html", "<html><title>证书探测</title></html>")
	makeApp(t, "named", `{}`, "index.html", "<html>无标题</html>")
	makeApp(t, "nospec", "", "index.html", "<html></html>")             // 无 app.quick：不是应用
	makeApp(t, "broken", `{不是 json`, "index.html", "<html></html>")     // 声明损坏：跳过
	makeApp(t, "escape", `{"entry":"../x.html"}`, "", "")               // 入口越界：跳过
	_ = os.WriteFile("apps/loose.html", []byte("<html></html>"), 0o644) // 平铺文件不是应用

	got := map[string]AppEntry{}
	for _, e := range (&AppsService{Fsys: osfs.OS{}}).List(context.Background()) {
		got[e.Name] = e
	}
	if len(got) != 3 {
		t.Fatalf("apps = %+v", got)
	}
	if e := got["plain"]; e.Kind != KindStatic || e.Title != "纯前端" {
		t.Fatalf("plain: %+v", e)
	}
	if e := got["svc"]; e.Kind != KindService || e.Title != "证书探测" {
		t.Fatalf("svc: %+v", e)
	}
	if e := got["named"]; e.Kind != KindStatic || e.Title != "named" {
		t.Fatalf("named: %+v", e)
	}
}

/* 头像：声明优先；未声明时探测目录里的常见头像文件名；都没有为空。 */
func TestAppsIcon(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll("apps", 0o755)
	makeApp(t, "declared", `{"icon":"art/custom.png"}`, "index.html", "<html></html>")
	makeApp(t, "detected", `{}`, "index.html", "<html></html>")
	_ = os.WriteFile("apps/detected/icon.svg", []byte("<svg/>"), 0o644)
	makeApp(t, "none", `{}`, "index.html", "<html></html>")

	got := map[string]AppEntry{}
	for _, e := range (&AppsService{Fsys: osfs.OS{}}).List(context.Background()) {
		got[e.Name] = e
	}
	if e := got["declared"]; e.Icon != "/apps/declared/art/custom.png" {
		t.Fatalf("声明优先: %q", e.Icon)
	}
	if e := got["detected"]; e.Icon != "/apps/detected/icon.svg" {
		t.Fatalf("目录探测: %q", e.Icon)
	}
	if e := got["none"]; e.Icon != "" {
		t.Fatalf("无头像应为空: %q", e.Icon)
	}
}

/* 启动：纯前端只回入口路径；带后端则把命令送进以应用目录为 cwd 的终端。 */
func TestAppsLaunch(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll("apps", 0o755)
	makeApp(t, "plain", `{"title":"纯前端"}`, "index.html", "<html></html>")
	makeApp(t, "svc", `{"backend":"python probe.py","entry":"main.html"}`, "main.html", "<html><title>探测</title></html>")

	term := &fakeTerm{}
	svc := &AppsService{Fsys: osfs.OS{}, Term: term}

	v, err := svc.Launch(context.Background(), "plain")
	if err != nil || v.Path != "/apps/plain/index.html" || v.TermID != "" || v.Kind != KindStatic {
		t.Fatalf("plain: %+v %v", v, err)
	}
	if len(term.calls) != 0 {
		t.Fatalf("纯前端不该起终端: %+v", term.calls)
	}

	v, err = svc.Launch(context.Background(), "svc")
	if err != nil {
		t.Fatal(err)
	}
	if v.Path != "/apps/svc/main.html" || v.Title != "探测" || v.TermID != "t1" {
		t.Fatalf("svc: %+v", v)
	}
	if len(term.calls) != 1 {
		t.Fatalf("calls: %+v", term.calls)
	}
	c := term.calls[0]
	if c.Origin != "快应用·svc" || c.Name != "快应用·svc" || c.Command != "python probe.py" {
		t.Fatalf("call: %+v", c)
	}
	if !filepath.IsAbs(c.Dir) || !strings.HasSuffix(filepath.ToSlash(c.Dir), "/apps/svc") {
		t.Fatalf("cwd 必须是应用目录的绝对路径: %q", c.Dir)
	}

	// 同名后端已在跑：复用会话，不重复起
	if v, err = svc.Launch(context.Background(), "svc"); err != nil || v.TermID != "t1" || len(term.calls) != 1 {
		t.Fatalf("reuse: %+v %v calls=%d", v, err, len(term.calls))
	}
	// shell 退出后会话已自行收掉（清单里没有它了），重开一个
	term.sessions = nil
	if _, err = svc.Launch(context.Background(), "svc"); err != nil || len(term.calls) != 2 {
		t.Fatalf("restart after exit: %v calls=%d", err, len(term.calls))
	}
}

/* 名单外的名字（含穿越写法）一律视作不存在；声明损坏给出具体原因。 */
func TestAppsLaunchErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll("apps", 0o755)
	makeApp(t, "broken", `{不是 json`, "index.html", "<html></html>")
	svc := &AppsService{Fsys: osfs.OS{}, Term: &fakeTerm{}}

	for _, name := range []string{"", "nope", "..", "../x", "a/b", `a\b`} {
		if _, err := svc.Launch(context.Background(), name); !errors.Is(err, ErrAppNotFound) {
			t.Fatalf("Launch(%q) = %v; want ErrAppNotFound", name, err)
		}
	}
	if _, err := svc.Launch(context.Background(), "broken"); err == nil || errors.Is(err, ErrAppNotFound) {
		t.Fatalf("损坏的声明要给出原因: %v", err)
	}
}

/* 未接线终端服务时，带后端应用明确报错而不是静默只开窗。 */
func TestAppsLaunchWithoutTerminal(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll("apps", 0o755)
	makeApp(t, "svc", `{"backend":"python probe.py"}`, "index.html", "<html></html>")
	if _, err := (&AppsService{Fsys: osfs.OS{}}).Launch(context.Background(), "svc"); err == nil {
		t.Fatal("Term 为空必须报错")
	}
}

/* 卸载：删目录、收掉仍在跑的后端终端、清钉选残留；名单外名字报不存在。 */
func TestAppsUninstall(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll("apps", 0o755)
	makeApp(t, "svc", `{"backend":"python probe.py"}`, "index.html", "<html></html>")

	hub := domain.NewHub()
	hub.Settings.PinnedApps = []string{"svc", "keep"}
	term := &fakeTerm{}
	svc := &AppsService{Fsys: osfs.OS{}, Term: term, Hub: hub}

	if _, err := svc.Launch(context.Background(), "svc"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Uninstall(context.Background(), "svc"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("apps", "svc")); !os.IsNotExist(err) {
		t.Fatalf("应用目录未删除: %v", err)
	}
	if !slices.Equal(term.closed, []string{"t1"}) {
		t.Fatalf("后端终端未收掉: %v", term.closed)
	}
	if got := hub.SettingsSnapshot().PinnedApps; !slices.Equal(got, []string{"keep"}) {
		t.Fatalf("钉选残留未清: %v", got)
	}
	if len(svc.List(context.Background())) != 0 {
		t.Fatal("卸载后清单应为空")
	}

	for _, name := range []string{"", "nope", "..", "../x", "a/b"} {
		if err := svc.Uninstall(context.Background(), name); !errors.Is(err, ErrAppNotFound) {
			t.Fatalf("Uninstall(%q) = %v; want ErrAppNotFound", name, err)
		}
	}
}
