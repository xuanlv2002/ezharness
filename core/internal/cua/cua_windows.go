//go:build windows

/*
Package cua 是电脑操作（computer use）的原生执行层（Windows 实现）：
枚举/激活顶层窗口、窗口截图、鼠标点击/拖拽/滚轮、键盘输入。

坐标约定：所有 (x,y) 以 Screenshot 返回的 PNG 像素为准——截图就是
GetWindowRect 区域在屏幕上的 1:1 像素（进程启动即 SetProcessDPIAware，
坐标都是物理像素），所以截图上的 (x,y) 加上窗口矩形原点就是屏幕坐标。

依赖只有 user32/gdi32/kernel32 的系统调用（golang.org/x/sys/windows 懒加载），
不带 cgo，也不引入第三方输入库。
*/
package cua

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procSetProcessDPIAware       = user32.NewProc("SetProcessDPIAware")
	procSendInput                = user32.NewProc("SendInput")
	procSetCursorPos             = user32.NewProc("SetCursorPos")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procGetWindowLongW           = user32.NewProc("GetWindowLongW")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procVkKeyScanW               = user32.NewProc("VkKeyScanW")
	procPrintWindow              = user32.NewProc("PrintWindow")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procScreenToClient           = user32.NewProc("ScreenToClient")
	procMapWindowPoints          = user32.NewProc("MapWindowPoints")
	procGetGUIThreadInfo         = user32.NewProc("GetGUIThreadInfo")
	procRealChildWindowFromPoint = user32.NewProc("RealChildWindowFromPoint")
	procGetWindow                = user32.NewProc("GetWindow")
	procWindowFromPoint          = user32.NewProc("WindowFromPoint")
	procGetAncestor              = user32.NewProc("GetAncestor")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")

	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
)

/* Supported 返回当前平台是否支持电脑操作。 */
func Supported() bool { return true }

var dpiOnce sync.Once

func initDPI() {
	dpiOnce.Do(func() { procSetProcessDPIAware.Call() })
}

/* Window 是一个可见的顶层窗口。 */
type Window struct {
	App        string `json:"app"` // 进程 exe 文件名（小写，如 notepad.exe）
	Title      string `json:"title"`
	PID        uint32 `json:"pid"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"w"`
	Height     int    `json:"h"`
	Foreground bool   `json:"foreground,omitempty"`
	Minimized  bool   `json:"minimized,omitempty"`
	Dialog     bool   `json:"dialog,omitempty"` // 同进程模态/被拥有的子窗口（另存为等）
	Class      string `json:"class,omitempty"`

	hwnd uintptr
}

type rect struct {
	Left, Top, Right, Bottom int32
}

const (
	gwlExStyle      = -20
	wsExToolWindow  = 0x00000080
	swShow          = 5
	swRestore       = 9
	srcCopy         = 0x00CC0020
	capCaptureBlt   = 0x40000000
	biRGB           = 0
	dibRGBColors    = 0
	processQueryLim = 0x1000

	/* 后台（不切前台）操作：PrintWindow 离屏渲染 + PostMessage 窗口消息 */
	pwRenderFullContent = 0x00000002
	wmMouseMove         = 0x0200
	wmLButtonDown       = 0x0201
	wmLButtonUp         = 0x0202
	wmRButtonDown       = 0x0204
	wmRButtonUp         = 0x0205
	wmMButtonDown       = 0x0207
	wmMButtonUp         = 0x0208
	wmMouseWheel        = 0x020A
	wmKeyDown           = 0x0100
	wmKeyUp             = 0x0101
	wmChar              = 0x0102
	mkLButton           = 0x0001
	mkRButton           = 0x0002
	mkMButton           = 0x0010
	gwChild             = 5
	gwOwner             = 4
	gaRoot              = 2
)

/* guiThreadInfo 是 Win32 GUITHREADINFO（GetGUIThreadInfo 取线程的焦点窗口）。 */
type guiThreadInfo struct {
	cbSize        uint32
	flags         uint32
	hwndActive    uintptr
	hwndFocus     uintptr
	hwndCapture   uintptr
	hwndMenuOwner uintptr
	hwndMoveSize  uintptr
	hwndCaret     uintptr
	rcCaret       rect
}

type point struct{ X, Y int32 }

/* ListWindows 枚举当前桌面上的可见顶层窗口（带标题或有一定尺寸的），前台窗口排最前。 */
func ListWindows() []Window {
	initDPI()
	fg, _, _ := procGetForegroundWindow.Call()
	var out []Window
	cb := windows.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		exIdx := int32(gwlExStyle)
		ex, _, _ := procGetWindowLongW.Call(hwnd, uintptr(exIdx))
		if ex&wsExToolWindow != 0 {
			return 1
		}
		title := windowText(hwnd)
		var r rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
		if w <= 0 || h <= 0 {
			return 1
		}
		if title == "" && (w < 200 || h < 200) {
			return 1 // 无标题的小窗（输入法/拖拽助手之类）不列
		}
		pid := windowPID(hwnd)
		app := processExe(pid)
		if app == "" {
			return 1
		}
		mn, _, _ := procIsIconic.Call(hwnd)
		cls := windowClass(hwnd)
		out = append(out, Window{
			App: app, Title: title, PID: pid,
			X: int(r.Left), Y: int(r.Top), Width: w, Height: h,
			Foreground: hwnd == fg, Minimized: mn != 0, Dialog: isDialog(hwnd, cls), Class: cls, hwnd: hwnd,
		})
		return 1
	})
	procEnumWindows.Call(cb, 0)
	// 过滤幽灵重复窗口：同 App+标题+几何的只保留最上层（枚举顺序靠前）那一个
	seen := map[string]bool{}
	dedup := out[:0]
	for _, w := range out {
		key := fmt.Sprintf("%s|%s|%d,%d,%d,%d", w.App, w.Title, w.X, w.Y, w.Width, w.Height)
		if seen[key] {
			continue
		}
		seen[key] = true
		dedup = append(dedup, w)
	}
	out = dedup
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Foreground != out[j].Foreground {
			return out[i].Foreground
		}
		return out[i].Width*out[i].Height > out[j].Width*out[j].Height
	})
	return out
}

func windowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return strings.TrimSpace(windows.UTF16ToString(buf))
}

func windowPID(hwnd uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func processExe(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, _, _ := procOpenProcess.Call(processQueryLim, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer windows.CloseHandle(windows.Handle(h))
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 || size == 0 {
		return ""
	}
	full := windows.UTF16ToString(buf[:size])
	return normalizeApp(filepath.Base(full))
}

/* normalizeApp 归一应用标识：小写、去空白。 */
func normalizeApp(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

/*
FindWindow 按应用 exe 名（可省 .exe）与可选的标题子串找目标窗口。
同名多窗时：标题完全相等优先，其次前台优先，再其次面积最大。
*/
func FindWindow(app, title string) (Window, error) {
	want := normalizeApp(app)
	if want == "" {
		return Window{}, errors.New("app 不能为空（用 list_windows 查进程名，如 notepad.exe）")
	}
	wantNoExt := strings.TrimSuffix(want, ".exe")
	wantTitle := strings.ToLower(strings.TrimSpace(title))
	exact := func(w *Window) bool {
		return strings.ToLower(strings.TrimSpace(w.Title)) == wantTitle
	}
	wins := ListWindows()
	var best *Window
	for i := range wins {
		w := &wins[i]
		appNoExt := strings.TrimSuffix(normalizeApp(w.App), ".exe")
		if appNoExt != wantNoExt {
			continue
		}
		if wantTitle != "" && !strings.Contains(strings.ToLower(w.Title), wantTitle) {
			continue
		}
		if best == nil || (wantTitle != "" && exact(w) != exact(best) && exact(w)) ||
			(exact(w) == exact(best) && w.Foreground && !best.Foreground) ||
			(exact(w) == exact(best) && w.Foreground == best.Foreground && w.Width*w.Height > best.Width*best.Height) {
			best = w
			continue
		}
	}
	if best == nil {
		return Window{}, fmt.Errorf("没找到应用 %s 的可见窗口（可先 computer action=list_windows 查看当前窗口与应用名）", app)
	}
	// 同进程有模态/被拥有的子窗口（如「另存为」对话框）时优先它：
	// 模态对话框打开时主窗口已不可交互，截图与动作都应指向对话框，
	// 否则截图看到对话框、点击却按主窗口坐标换算，必然错位。
	var dlg *Window
	for i := range wins {
		w := &wins[i]
		if w.hwnd == best.hwnd || w.PID != best.PID || !w.Dialog {
			continue
		}
		if wantTitle != "" && !strings.Contains(strings.ToLower(w.Title), wantTitle) {
			continue
		}
		if dlg == nil || (wantTitle != "" && exact(w) && !exact(dlg)) ||
			(exact(w) == exact(dlg) && w.Foreground && !dlg.Foreground) {
			dlg = w
		}
	}
	if dlg != nil {
		return *dlg, nil
	}
	return *best, nil
}

/* Activate 把窗口恢复并切到前台（返回刷新后的窗口几何）。 */
func activate(w Window) Window {
	if v, _, _ := procIsIconic.Call(w.hwnd); v != 0 {
		procShowWindow.Call(w.hwnd, swRestore)
	} else {
		procShowWindow.Call(w.hwnd, swShow)
	}
	procSetForegroundWindow.Call(w.hwnd)
	time.Sleep(150 * time.Millisecond)
	var r rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	w.X, w.Y = int(r.Left), int(r.Top)
	w.Width, w.Height = int(r.Right-r.Left), int(r.Bottom-r.Top)
	return w
}

/* ActivateApp 激活指定应用的窗口（把它带到前台）。 */
func ActivateApp(app, title string) (Window, error) {
	w, err := FindWindow(app, title)
	if err != nil {
		return Window{}, err
	}
	w = activate(w)
	return w, nil
}

/*
Screenshot 截窗口当前内容。background=true 时用 PrintWindow 让窗口离屏渲染
（PW_RENDERFULLCONTENT）——不切到前台、不动鼠标，被遮挡也能截；渲染失败
（全黑 / 最小化 / 特殊窗口）时自动回退到「激活窗口 + 屏幕区域 BitBlt」。
返回 PNG、窗口几何、是否用了后台渲染。
*/
func Screenshot(app, title string, background bool) ([]byte, Window, bool, error) {
	return Capture(app, title, background)
}

/* PeekWin 按已解析的窗口句柄离屏抓图（不重新按标题找窗口——动作后对话框可能已关闭或变化）。 */
func PeekWin(w Window) (*image.RGBA, error) {
	initDPI()
	var r rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	w.X, w.Y = int(r.Left), int(r.Top)
	w.Width, w.Height = int(r.Right-r.Left), int(r.Bottom-r.Top)
	img, ok := captureImage(w, false)
	if !ok {
		return nil, errors.New("后台离屏抓图失败（窗口不支持 PrintWindow 或已最小化）")
	}
	return img, nil
}

/* CaptureWin 按已解析的窗口句柄抓图（PNG）；background=true 离屏失败时回退前台抓屏。 */
func CaptureWin(w Window, background bool) ([]byte, Window, bool, error) {
	initDPI()
	var r rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	w.X, w.Y = int(r.Left), int(r.Top)
	w.Width, w.Height = int(r.Right-r.Left), int(r.Bottom-r.Top)
	if background {
		if png, ok := captureWindow(w, false); ok {
			return png, w, true, nil
		}
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, false, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	png, ok := captureWindow(w, true)
	if !ok {
		return nil, w, false, errors.New("截图失败（BitBlt 抓屏失败）")
	}
	return png, w, false, nil
}

/* HitTestWin 按已解析的窗口句柄做坐标命中测试。 */
func HitTestWin(w Window, x, y int) HitInfo {
	sx, sy := w.X+x, w.Y+y
	ptVal := uintptr(uint32(int32(sx))) | uintptr(uint32(int32(sy)))<<32
	child, _, _ := procWindowFromPoint.Call(ptVal)
	if child == 0 {
		return HitInfo{TopApp: w.App, TopTitle: w.Title, SameWindow: true}
	}
	root, _, _ := procGetAncestor.Call(child, gaRoot)
	if root == 0 {
		root = child
	}
	pid := windowPID(root)
	return HitInfo{
		TopApp:     processExe(pid),
		TopTitle:   windowText(root),
		TopClass:   windowClass(root),
		ChildClass: windowClass(child),
		SameWindow: root == w.hwnd || pid == windowPID(w.hwnd),
	}
}

/* Capture 与 Screenshot 同义：抓取目标窗口当前画面（PNG 字节），不落盘。 */
func Capture(app, title string, background bool) ([]byte, Window, bool, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, false, err
	}
	if background {
		if png, ok := captureWindow(w, false); ok {
			return png, w, true, nil
		}
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, false, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	png, ok := captureWindow(w, true)
	if !ok {
		return nil, w, false, errors.New("截图失败（BitBlt 抓屏失败）")
	}
	return png, w, false, nil
}

/*
	captureImage 抓窗口画面（RGBA，含同进程弹出层合成）。fromScreen=true 从屏幕 BitBlt（需先激活）；

false 用 PrintWindow 离屏渲染（不抢焦点）；离屏结果全黑视为失败。
*/
func captureImage(w Window, fromScreen bool) (*image.RGBA, bool) {
	img, ok := grabWindow(w, fromScreen)
	if !ok {
		return nil, false
	}
	compositePopups(w, img, fromScreen)
	return img, true
}

/*
	captureWindow 抓窗口区域并编码 PNG（含同进程弹出层合成）。fromScreen=true 从屏幕 BitBlt（需先激活）；

false 用 PrintWindow 离屏渲染（不抢焦点）；离屏结果全黑视为失败。
*/
func captureWindow(w Window, fromScreen bool) ([]byte, bool) {
	img, ok := captureImage(w, fromScreen)
	if !ok {
		return nil, false
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

/*
Peek 纯后台离屏抓图（PrintWindow，不激活窗口、不抢焦点）。
与 Capture 不同：离屏失败直接报错，不回退前台（用于动作前后像素对比，
不能因为抓图而改变窗口焦点）。
*/
func Peek(app, title string) (*image.RGBA, Window, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, err
	}
	img, ok := captureImage(w, false)
	if !ok {
		return nil, w, errors.New("后台离屏抓图失败（窗口不支持 PrintWindow 或已最小化）")
	}
	return img, w, nil
}

/* Snapshot 抓图并返回 RGBA（background=true 离屏渲染失败时回退前台抓屏，与 Capture 同）。 */
func Snapshot(app, title string, background bool) (*image.RGBA, Window, bool, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, false, err
	}
	if background {
		if img, ok := captureImage(w, false); ok {
			return img, w, true, nil
		}
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, false, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	img, ok := captureImage(w, true)
	if !ok {
		return nil, w, false, errors.New("截图失败（BitBlt 抓屏失败）")
	}
	return img, w, false, nil
}

/* EncodePNG 把 RGBA 画面编码成 PNG 字节。 */
func EncodePNG(img *image.RGBA) ([]byte, error) {
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

/*
grabWindow 抓一个窗口的像素（fromScreen=true 从屏幕 BitBlt；false 用 PrintWindow 离屏）。
返回 RGBA；离屏渲染全黑视为失败。
*/
func grabWindow(w Window, fromScreen bool) (*image.RGBA, bool) {
	ww, hh := w.Width, w.Height
	if ww <= 0 || hh <= 0 {
		return nil, false
	}
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return nil, false
	}
	defer procReleaseDC.Call(0, hdc)
	mem, _, _ := procCreateCompatibleDC.Call(hdc)
	if mem == 0 {
		return nil, false
	}
	defer procDeleteDC.Call(mem)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(ww), uintptr(hh))
	if bmp == 0 {
		return nil, false
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	var ok uintptr
	if fromScreen {
		ok, _, _ = procBitBlt.Call(mem, 0, 0, uintptr(ww), uintptr(hh), hdc, uintptr(int32(w.X)), uintptr(int32(w.Y)), srcCopy|capCaptureBlt)
	} else {
		ok, _, _ = procPrintWindow.Call(w.hwnd, mem, pwRenderFullContent)
	}
	procSelectObject.Call(mem, old)
	if ok == 0 {
		return nil, false
	}
	var bi bitmapInfoHeader
	bi.biSize = uint32(unsafe.Sizeof(bi))
	bi.biWidth = int32(ww)
	bi.biHeight = -int32(hh) // 负值 = 自顶向下
	bi.biPlanes = 1
	bi.biBitCount = 32
	bi.biCompression = biRGB
	buf := make([]byte, ww*hh*4)
	lines, _, _ := procGetDIBits.Call(mem, bmp, 0, uintptr(hh), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors)
	if lines == 0 {
		return nil, false
	}
	// BGRA（alpha 无意义）→ RGBA；离屏渲染全黑 = 窗口不支持 PrintWindow，交给调用方回退
	black := true
	for i := 0; i+3 < len(buf); i += 4 {
		b, g, r := buf[i], buf[i+1], buf[i+2]
		if b != 0 || g != 0 || r != 0 {
			black = false
		}
		buf[i], buf[i+2] = r, b
		buf[i+3] = 255
	}
	if !fromScreen && black {
		return nil, false
	}
	return &image.RGBA{Pix: buf, Stride: ww * 4, Rect: image.Rect(0, 0, ww, hh)}, true
}

/* windowClass 返回窗口类名（如菜单 #32768、对话框 #32770）。 */
/* isDialog 判断窗口是否是被拥有的子窗口/标准对话框（#32770）。 */
func isDialog(hwnd uintptr, cls string) bool {
	if cls == "#32770" {
		return true
	}
	if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
		return true
	}
	return false
}

func windowClass(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

/*
compositePopups 把同进程的弹出层（下拉菜单 #32768 / XAML flyout / tooltip 等，
都是独立顶层窗口，PrintWindow 截主窗口时看不到它们）按屏幕位置叠到主窗口截图上，
使点开的下拉/菜单在截图里可见。只叠与主窗口矩形相交的；对话框 #32770 不叠。
*/
func compositePopups(w Window, base *image.RGBA, fromScreen bool) {
	mainPID := windowPID(w.hwnd)
	type pop struct {
		win Window
	}
	var pops []pop
	cb := windows.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if hwnd == w.hwnd {
			return 1
		}
		if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		if mn, _, _ := procIsIconic.Call(hwnd); mn != 0 {
			return 1
		}
		if windowPID(hwnd) != mainPID {
			return 1
		}
		if windowClass(hwnd) == "#32770" {
			return 1
		}
		var r rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		pw, ph := int(r.Right-r.Left), int(r.Bottom-r.Top)
		if pw <= 0 || ph <= 0 {
			return 1
		}
		// 与主窗口矩形有交集才叠
		if int(r.Right) <= w.X || int(r.Left) >= w.X+w.Width || int(r.Bottom) <= w.Y || int(r.Top) >= w.Y+w.Height {
			return 1
		}
		pops = append(pops, pop{Window{X: int(r.Left), Y: int(r.Top), Width: pw, Height: ph, hwnd: hwnd}})
		return 1
	})
	procEnumWindows.Call(cb, 0)
	// EnumWindows 按 z 序自顶向下；反向绘制，保证越靠上的弹层最后画
	for i := len(pops) - 1; i >= 0; i-- {
		sub := pops[i].win
		pimg, ok := grabWindow(sub, false)
		if !ok {
			// 离屏失败（自绘弹层等）：从屏幕直接抓（弹层在屏幕上可见）
			pimg, ok = grabWindow(sub, true)
		}
		if !ok {
			continue
		}
		off := image.Pt(sub.X-w.X, sub.Y-w.Y)
		// 裁到主窗口范围内
		srcPt := image.Pt(0, 0)
		dstRect := image.Rect(off.X, off.Y, off.X+sub.Width, off.Y+sub.Height)
		clip := dstRect.Intersect(base.Rect)
		if clip.Empty() {
			continue
		}
		srcPt = srcPt.Add(clip.Min.Sub(dstRect.Min))
		draw.Draw(base, clip, pimg, srcPt, draw.Over)
	}
}

/* ── 后台输入（PostMessage 窗口消息，不抢焦点、不动鼠标） ── */

func lparam(x, y int) uintptr {
	return uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16)
}

/*
childAt 在顶层窗口 hwnd 内、屏幕点 (sx,sy) 处找最深的子窗口，并返回该点
在子窗口客户区里的坐标（后台点击要发给真正接收消息的子控件，例如
记事本的编辑区）。
*/
func childAt(hwnd uintptr, sx, sy int) (uintptr, int, int) {
	pt := point{X: int32(sx), Y: int32(sy)}
	cur := hwnd
	procScreenToClient.Call(cur, uintptr(unsafe.Pointer(&pt)))
	for depth := 0; depth < 8; depth++ {
		c, _, _ := procRealChildWindowFromPoint.Call(cur, uintptr(unsafe.Pointer(&pt)))
		if c == 0 || c == cur {
			break
		}
		procMapWindowPoints.Call(cur, c, uintptr(unsafe.Pointer(&pt)), 1)
		cur = c
	}
	return cur, int(pt.X), int(pt.Y)
}

/* focusWindow 取目标窗口所属 GUI 线程的键盘焦点窗口（后台输入要发给它）。 */
func focusWindow(hwnd uintptr) uintptr {
	var pid uint32
	tid, _, _ := procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if tid == 0 {
		return hwnd
	}
	var info guiThreadInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, _ := procGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&info)))
	if r != 0 && info.hwndFocus != 0 {
		return info.hwndFocus
	}
	return hwnd
}

func postMsg(hwnd uintptr, msg uint32, wp, lp uintptr) {
	procPostMessageW.Call(hwnd, uintptr(msg), wp, lp)
}

/* buttonMsgs 返回 down/up 消息与 wParam 键状态标志。 */
func buttonMsgs(button string) (down, up uint32, flag uintptr, err error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return wmLButtonDown, wmLButtonUp, mkLButton, nil
	case "right":
		return wmRButtonDown, wmRButtonUp, mkRButton, nil
	case "middle":
		return wmMButtonDown, wmMButtonUp, mkMButton, nil
	}
	return 0, 0, 0, fmt.Errorf("未知 button %q（left/right/middle）", button)
}

/* ── 输入（SendInput） ── */

type mouseInput struct {
	dx, dy    int32
	mouseData uint32
	flags     uint32
	time      uint32
	extraInfo uintptr
}

type keybdInput struct {
	vk, scan  uint16
	flags     uint32
	time      uint32
	extraInfo uintptr
}

/* input 是 Win32 INPUT 布局：类型（4 字节）+ 对齐填充 + 联合体（mouseInput 最大，32 字节 on x64）。 */
type input struct {
	typ uint32
	mi  mouseInput
}

const (
	inputMouse = 0
	inputKey   = 1

	meMove       = 0x0001
	meLeftDown   = 0x0002
	meLeftUp     = 0x0004
	meRightDown  = 0x0008
	meRightUp    = 0x0010
	meMiddleDown = 0x0020
	meMiddleUp   = 0x0040
	meWheel      = 0x0800

	keKeyUp      = 0x0002
	keUnicode    = 0x0004
	keExtended   = 0x0001
	wheelNotches = 120
)

func sendMouse(flags uint32, data uint32) {
	var in input
	in.typ = inputMouse
	in.mi.flags = flags
	in.mi.mouseData = data
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func sendKey(vk, scan uint16, flags uint32) {
	var in input
	in.typ = inputKey
	ki := (*keybdInput)(unsafe.Pointer(&in.mi))
	ki.vk, ki.scan, ki.flags = vk, scan, flags
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

func mouseFlags(button string) (down, up uint32, err error) {
	switch strings.ToLower(strings.TrimSpace(button)) {
	case "", "left":
		return meLeftDown, meLeftUp, nil
	case "right":
		return meRightDown, meRightUp, nil
	case "middle":
		return meMiddleDown, meMiddleUp, nil
	}
	return 0, 0, fmt.Errorf("未知 button %q（left/right/middle）", button)
}

/*
Click 在窗口截图坐标 (x,y) 处点击（button=left/right/middle，count 次）。
background=true：PostMessage 发给该点下的子窗口（不切前台、不动鼠标）；
false：激活窗口后用 SendInput 真实点击。
*/
func Click(app, title string, x, y int, button string, count int, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if count <= 0 {
		count = 1
	}
	if background {
		down, up, flag, err := buttonMsgs(button)
		if err != nil {
			return err
		}
		target, cx, cy := childAt(w.hwnd, w.X+x, w.Y+y)
		lp := lparam(cx, cy)
		for i := 0; i < count; i++ {
			postMsg(target, down, flag, lp)
			time.Sleep(25 * time.Millisecond)
			postMsg(target, up, 0, lp)
			time.Sleep(60 * time.Millisecond)
		}
		return nil
	}
	down, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	w = activate(w)
	sx, sy := w.X+x, w.Y+y
	sendMouseMoveAbs(sx, sy)
	time.Sleep(40 * time.Millisecond)
	for i := 0; i < count; i++ {
		sendMouse(down, 0)
		time.Sleep(25 * time.Millisecond)
		sendMouse(up, 0)
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}

/* Drag 从 (x1,y1) 拖到 (x2,y2)（截图坐标）。background 同上。 */
func Drag(app, title string, x1, y1, x2, y2 int, button string, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if background {
		down, up, flag, err := buttonMsgs(button)
		if err != nil {
			return err
		}
		target, sx, sy := childAt(w.hwnd, w.X+x1, w.Y+y1)
		postMsg(target, down, flag, lparam(sx, sy))
		time.Sleep(60 * time.Millisecond)
		const steps = 12
		for i := 1; i <= steps; i++ {
			px := w.X + x1 + (x2-x1)*i/steps
			py := w.Y + y1 + (y2-y1)*i/steps
			pt := point{X: int32(px), Y: int32(py)}
			procScreenToClient.Call(target, uintptr(unsafe.Pointer(&pt)))
			postMsg(target, wmMouseMove, flag, lparam(int(pt.X), int(pt.Y)))
			time.Sleep(15 * time.Millisecond)
		}
		px := w.X + x2
		py := w.Y + y2
		pt := point{X: int32(px), Y: int32(py)}
		procScreenToClient.Call(target, uintptr(unsafe.Pointer(&pt)))
		time.Sleep(60 * time.Millisecond)
		postMsg(target, up, 0, lparam(int(pt.X), int(pt.Y)))
		return nil
	}
	down, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	w = activate(w)
	sendMouseMoveAbs(w.X+x1, w.Y+y1)
	time.Sleep(60 * time.Millisecond)
	sendMouse(down, 0)
	time.Sleep(60 * time.Millisecond)
	const steps = 12
	for i := 1; i <= steps; i++ {
		x := w.X + x1 + (x2-x1)*i/steps
		y := w.Y + y1 + (y2-y1)*i/steps
		sendMouseMoveAbs(x, y)
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	sendMouse(up, 0)
	return nil
}

/*
Scroll 在 (x,y) 处滚轮：amount 为正向上滚、负向下滚（单位=格/notch，
Windows 一格 120）。x,y 都 ≥0 才定位；background 同上。
*/
func Scroll(app, title string, x, y, amount int, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if amount == 0 {
		return errors.New("amount 不能为 0（正=向上，负=向下）")
	}
	dir := 1
	if amount < 0 {
		dir = -1
		amount = -amount
	}
	if background {
		target := w.hwnd
		if x >= 0 && y >= 0 {
			target, _, _ = childAt(w.hwnd, w.X+x, w.Y+y)
		}
		lp := lparam(w.X+max(x, 0), w.Y+max(y, 0))
		for i := 0; i < amount; i++ {
			delta := uint16(int16(dir * wheelNotches))
			postMsg(target, wmMouseWheel, uintptr(delta)<<16, lp)
			time.Sleep(30 * time.Millisecond)
		}
		return nil
	}
	w = activate(w)
	if x >= 0 && y >= 0 {
		sendMouseMoveAbs(w.X+x, w.Y+y)
		time.Sleep(30 * time.Millisecond)
	}
	for i := 0; i < amount; i++ {
		sendMouse(meWheel, uint32(int32(dir*wheelNotches)))
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

/*
Type 把文本逐字输入到窗口（Unicode 注入，不受输入法/键盘布局影响；\n = 回车）。
background=true：WM_CHAR 发给该线程的焦点控件（不切前台）；对 Chromium/Electron
等自绘输入的应用可能无效，需改 background=false。
*/
func Type(app, title, text string, background bool) error {
	if text == "" {
		return errors.New("text 不能为空")
	}
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if background {
		target := focusWindow(w.hwnd)
		for _, r := range text {
			if r == '\n' {
				postMsg(target, wmKeyDown, vkReturn, 0)
				postMsg(target, wmKeyUp, vkReturn, 0)
				time.Sleep(15 * time.Millisecond)
				continue
			}
			for _, u := range utf16.Encode([]rune{r}) {
				postMsg(target, wmChar, uintptr(u), 1)
			}
			time.Sleep(3 * time.Millisecond)
		}
		return nil
	}
	activate(w)
	time.Sleep(80 * time.Millisecond)
	for _, r := range text {
		if r == '\n' {
			sendKey(vkReturn, 0, 0)
			sendKey(vkReturn, 0, keKeyUp)
			time.Sleep(15 * time.Millisecond)
			continue
		}
		units := utf16.Encode([]rune{r})
		for _, u := range units {
			sendKey(0, u, keUnicode)
			sendKey(0, u, keUnicode|keKeyUp)
		}
		time.Sleep(3 * time.Millisecond)
	}
	return nil
}

/*
Key 按下组合键，如 "enter"、"tab"、"ctrl+a"、"ctrl+shift+s"、"alt+f4"。

	background=true：WM_KEYDOWN/UP 发给焦点控件（带修饰键的组合键在后台可能不生效，需改 background=false）。
*/
func Key(app, title, keys string, background bool) error {
	combo := strings.TrimSpace(keys)
	if combo == "" {
		return errors.New("keys 不能为空（如 enter、ctrl+a、alt+f4）")
	}
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	parts := strings.Split(combo, "+")
	clean := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return fmt.Errorf("无法解析按键 %q", keys)
	}
	type kv struct {
		vk  uint16
		ext bool
	}
	all := make([]kv, 0, len(clean))
	for _, p := range clean {
		vk, ext, ok := parseKeyName(p)
		if !ok {
			return fmt.Errorf("不认识的按键名 %q（可用：enter/tab/esc/space/backspace/delete/up/down/left/right/home/end/pageup/pagedown/f1-f12/单个字符/ctrl/alt/shift/win，用 + 连接组合）", p)
		}
		all = append(all, kv{vk, ext})
	}
	if background {
		target := focusWindow(w.hwnd)
		for _, k := range all {
			postMsg(target, wmKeyDown, uintptr(k.vk), 1)
			time.Sleep(10 * time.Millisecond)
		}
		for i := len(all) - 1; i >= 0; i-- {
			postMsg(target, wmKeyUp, uintptr(all[i].vk), 1)
			time.Sleep(10 * time.Millisecond)
		}
		return nil
	}
	activate(w)
	time.Sleep(80 * time.Millisecond)
	for _, k := range all {
		flags := uint32(0)
		if k.ext {
			flags |= keExtended
		}
		sendKey(k.vk, 0, flags)
		time.Sleep(10 * time.Millisecond)
	}
	for i := len(all) - 1; i >= 0; i-- {
		k := all[i]
		flags := uint32(keKeyUp)
		if k.ext {
			flags |= keExtended
		}
		sendKey(k.vk, 0, flags)
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

const (
	vkBack     = 0x08
	vkTab      = 0x09
	vkReturn   = 0x0D
	vkShift    = 0x10
	vkControl  = 0x11
	vkMenu     = 0x12
	vkEscape   = 0x1B
	vkSpace    = 0x20
	vkPageUp   = 0x21
	vkPageDown = 0x22
	vkEnd      = 0x23
	vkHome     = 0x24
	vkLeft     = 0x25
	vkUp       = 0x26
	vkRight    = 0x27
	vkDown     = 0x28
	vkInsert   = 0x2D
	vkDelete   = 0x2E
	vkLWin     = 0x5B
	vkF1       = 0x70
	vkF12      = 0x7B
)

func parseKeyName(name string) (vk uint16, ext bool, ok bool) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch n {
	case "backspace", "back":
		return vkBack, false, true
	case "tab":
		return vkTab, false, true
	case "enter", "return":
		return vkReturn, false, true
	case "esc", "escape":
		return vkEscape, false, true
	case "space":
		return vkSpace, false, true
	case "delete", "del":
		return vkDelete, true, true
	case "insert", "ins":
		return vkInsert, true, true
	case "up":
		return vkUp, true, true
	case "down":
		return vkDown, true, true
	case "left":
		return vkLeft, true, true
	case "right":
		return vkRight, true, true
	case "home":
		return vkHome, true, true
	case "end":
		return vkEnd, true, true
	case "pageup", "pgup":
		return vkPageUp, true, true
	case "pagedown", "pgdn":
		return vkPageDown, true, true
	case "ctrl", "control":
		return vkControl, false, true
	case "shift":
		return vkShift, false, true
	case "alt":
		return vkMenu, false, true
	case "win", "meta", "cmd":
		return vkLWin, true, true
	}
	if len(n) >= 2 && n[0] == 'f' {
		if num, err := parseInt(n[1:]); err == nil && num >= 1 && num <= 12 {
			return uint16(vkF1 + num - 1), false, true
		}
	}
	if len(n) == 1 {
		c := n[0]
		switch {
		case c >= 'a' && c <= 'z':
			return uint16('A' + c - 'a'), false, true
		case c >= '0' && c <= '9':
			return uint16(c), false, true
		}
		r, _, _ := procVkKeyScanW.Call(uintptr(rune(c)))
		if r != 0 && r != 0xFFFF {
			return uint16(r & 0xFF), false, true
		}
	}
	return 0, false, false
}

func parseInt(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}
