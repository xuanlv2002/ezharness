//go:build !windows

/*
Package cua 的电脑操作（computer use）执行层：非 Windows 平台占位实现。

当前只做了 Windows（user32/gdi32 系统调用）；macOS/其他平台调用返回
明确的不支持错误，模型如实告诉用户。
*/
package cua

import (
	"errors"
	"image"
)

/* ErrUnsupported 表示当前平台不支持电脑操作。 */
var ErrUnsupported = errors.New("当前平台暂不支持电脑操作（当前仅 Windows 实现）")

/* Supported 返回当前平台是否支持电脑操作。 */
func Supported() bool { return false }

/* Window 与 Windows 实现同形（跨平台共用结构）。 */
type Window struct {
	App        string `json:"app"`
	Title      string `json:"title"`
	PID        uint32 `json:"pid"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"w"`
	Height     int    `json:"h"`
	Foreground bool   `json:"foreground,omitempty"`
	Minimized  bool   `json:"minimized,omitempty"`
	Dialog     bool   `json:"dialog,omitempty"`
	Class      string `json:"class,omitempty"`
}

func ListWindows() []Window                         { return nil }
func FindWindow(app, title string) (Window, error)  { return Window{}, ErrUnsupported }
func ActivateApp(app, title string) (Window, error) { return Window{}, ErrUnsupported }
func Screenshot(app, title string, background bool) ([]byte, Window, bool, error) {
	return nil, Window{}, false, ErrUnsupported
}
func Click(app, title string, x, y int, button string, count int, background bool) error {
	return ErrUnsupported
}
func Drag(app, title string, x1, y1, x2, y2 int, button string, background bool) error {
	return ErrUnsupported
}
func Scroll(app, title string, x, y, amount int, background bool) error { return ErrUnsupported }
func Type(app, title, text string, background bool) error               { return ErrUnsupported }
func Key(app, title, keys string, background bool) error                { return ErrUnsupported }
func Peek(app, title string) (*image.RGBA, Window, error) {
	return nil, Window{}, ErrUnsupported
}
func Snapshot(app, title string, background bool) (*image.RGBA, Window, bool, error) {
	return nil, Window{}, false, ErrUnsupported
}
func EncodePNG(img *image.RGBA) ([]byte, error)                { return nil, ErrUnsupported }
func Diff(a, b *image.RGBA) Change                             { return Change{} }
func Hover(app, title string, x, y int, background bool) error { return ErrUnsupported }
func MouseDown(app, title string, x, y int, button string, background bool) error {
	return ErrUnsupported
}
func MouseMove(app, title string, x, y int, button string, steps, durationMs int, background bool) error {
	return ErrUnsupported
}
func MouseUp(app, title string, x, y int, button string, background bool) error {
	return ErrUnsupported
}
func DragEx(app, title string, x1, y1, x2, y2 int, button string, steps, durationMs int, background bool) error {
	return ErrUnsupported
}
func HitTest(app, title string, x, y int) (HitInfo, error) { return HitInfo{}, ErrUnsupported }
func ClipboardGet() (string, error)                        { return "", ErrUnsupported }
func ClipboardSet(text string) error                       { return ErrUnsupported }
func Elements(app, title string, max int, role, name string) ([]Element, Window, error) {
	return nil, Window{}, ErrUnsupported
}
func FindElement(app, title, role, name string) (Element, []Element, Window, error) {
	return Element{}, nil, Window{}, ErrUnsupported
}
func OCR(pngPath, lang string) (OCRResult, error) { return OCRResult{}, ErrUnsupported }
func ScreenShot() ([]byte, ScreenRect, error)     { return nil, ScreenRect{}, ErrUnsupported }
func SelfDrawnClass(cls string) bool              { return false }
func PeekWin(w Window) (*image.RGBA, error)       { return nil, ErrUnsupported }
func CaptureWin(w Window, background bool) ([]byte, Window, bool, error) {
	return nil, Window{}, false, ErrUnsupported
}
func HitTestWin(w Window, x, y int) HitInfo { return HitInfo{} }
