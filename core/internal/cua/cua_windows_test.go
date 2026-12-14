//go:build windows

package cua

import (
	"runtime"
	"testing"
)

/* TestListWindowsDoesNotPanic：枚举窗口不崩；桌面会话下应能列出至少一个可见窗口。 */
func TestListWindowsDoesNotPanic(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	wins := ListWindows()
	if len(wins) == 0 {
		t.Log("no visible top-level windows (headless session?)——仅验证不崩溃")
		return
	}
	for _, w := range wins {
		if w.App == "" || w.Width <= 0 || w.Height <= 0 {
			t.Errorf("invalid window entry: %+v", w)
		}
	}
	t.Logf("列举到 %d 个可见窗口，首个：%s / %q", len(wins), wins[0].App, wins[0].Title)
}

/* TestClickMissingApp：找不到的应用返回明确错误而不是崩。 */
func TestClickMissingApp(t *testing.T) {
	if _, err := FindWindow("definitely_not_a_real_app_xyz.exe", ""); err == nil {
		t.Fatal("expected error for missing app")
	}
}
