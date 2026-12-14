//go:build windows

package cua

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

/* TestClipboardRoundTrip：剪贴板写入后能原样读回（含中文）。 */
func TestClipboardRoundTrip(t *testing.T) {
	old, _ := ClipboardGet()
	defer func() { _ = ClipboardSet(old) }()
	want := "ezharness 剪贴板测试 123 ABC"
	if err := ClipboardSet(want); err != nil {
		t.Fatalf("ClipboardSet: %v", err)
	}
	got, err := ClipboardGet()
	if err != nil {
		t.Fatalf("ClipboardGet: %v", err)
	}
	if got != want {
		t.Fatalf("clipboard = %q, want %q", got, want)
	}
}

/* TestSelfDrawnClass：典型自绘/MFC 窗口类判定。 */
func TestSelfDrawnClass(t *testing.T) {
	for _, c := range []string{"Chrome_WidgetWin_1", "Afx:0000000140000000:8:abc", "MSPaintApp", "WinUIDesktopWin32WindowClass"} {
		if !SelfDrawnClass(c) {
			t.Errorf("%q 应判为自绘/MFC", c)
		}
	}
	for _, c := range []string{"Notepad", "#32770", "Write", ""} {
		if SelfDrawnClass(c) {
			t.Errorf("%q 不应判为自绘/MFC", c)
		}
	}
}

/* TestDiffSynthetic：合成两张图验证 Diff 的变化计数与包围盒。 */
func TestDiffSynthetic(t *testing.T) {
	a := newTestRGBA(10, 10)
	b := newTestRGBA(10, 10)
	if ch := Diff(a, b); ch.Changed() {
		t.Fatalf("identical images changed: %+v", ch)
	}
	for y := 2; y < 4; y++ {
		for x := 1; x < 4; x++ {
			i := b.PixOffset(x, y)
			b.Pix[i], b.Pix[i+1], b.Pix[i+2] = 255, 255, 255
		}
	}
	ch := Diff(a, b)
	if !ch.Changed() || ch.ChangedPixels != 6 || ch.X != 1 || ch.Y != 2 || ch.W != 3 || ch.H != 2 {
		t.Fatalf("diff = %+v", ch)
	}
	c := newTestRGBA(5, 5)
	if ch := Diff(a, c); ch.SameSize || !ch.Changed() {
		t.Fatalf("different size should count as changed: %+v", ch)
	}
}

/* TestElementsAndOCRSmoke：对第一个可见窗口跑 Elements 与 OCR（无窗口则跳过）。 */
func TestElementsAndOCRSmoke(t *testing.T) {
	wins := ListWindows()
	if len(wins) == 0 {
		t.Skip("no visible window")
	}
	w := wins[0]
	elems, _, err := Elements(w.App, w.Title, 20, "", "")
	if err != nil {
		t.Fatalf("Elements(%s): %v", w.App, err)
	}
	t.Logf("window %s / %q: %d elements", w.App, w.Title, len(elems))
	img, win, _, err := Snapshot(w.App, w.Title, true)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	png, err := EncodePNG(img)
	if err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, png, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := OCR(path, "")
	if err != nil {
		t.Fatalf("OCR: %v", err)
	}
	t.Logf("window %s: OCR lang=%s lines=%d", win.Title, res.Lang, len(res.Lines))
	if res.Error != "" && !strings.Contains(res.Error, "no ocr") {
		t.Logf("ocr error: %s", res.Error)
	}
}

func newTestRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	return img
}
