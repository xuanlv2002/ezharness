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
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procAttachThreadInput        = user32.NewProc("AttachThreadInput")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procGetWindowLongW           = user32.NewProc("GetWindowLongW")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procVkKeyScanW               = user32.NewProc("VkKeyScanW")
	procPrintWindow              = user32.NewProc("PrintWindow")
	procGetWindow                = user32.NewProc("GetWindow")
	procWindowFromPoint          = user32.NewProc("WindowFromPoint")
	procGetAncestor              = user32.NewProc("GetAncestor")
	procEnumChildWindows         = user32.NewProc("EnumChildWindows")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")

	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procGetCurrentThreadId         = kernel32.NewProc("GetCurrentThreadId")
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
	Dialog     bool     `json:"dialog,omitempty"` // 同进程模态/被拥有的子窗口（另存为等）
	Class      string   `json:"class,omitempty"`
	/* Hosted 是窗口子控件里属于其他进程的 exe（UWP：顶层窗口属 ApplicationFrameHost.exe，
	   真实应用 exe 在子窗口里，如 calculatorapp.exe）。app 匹配时两者都认。 */
	Hosted []string `json:"hosted,omitempty"`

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

	/* PrintWindow 离屏渲染（截图用，不控制输入） */
	pwRenderFullContent = 0x00000002
	gwOwner             = 4
	gaRoot              = 2
)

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
			Foreground: hwnd == fg, Minimized: mn != 0, Dialog: isDialog(hwnd, cls), Class: cls,
			Hosted: hostedApps(hwnd, cls, app), hwnd: hwnd,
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

/* hostedApps 收集 UWP 宿主窗口（ApplicationFrameWindow）子控件里其他进程的 exe 名
（如计算器：顶层 applicationframehost.exe，子窗口 calculatorapp.exe）。非宿主窗口返回 nil。 */
func hostedApps(hwnd uintptr, cls, selfApp string) []string {
	if cls != "ApplicationFrameWindow" {
		return nil
	}
	var out []string
	cb := windows.NewCallback(func(child uintptr, _ uintptr) uintptr {
		if exe := processExe(windowPID(child)); exe != "" && exe != selfApp && !containsStr(out, exe) {
			out = append(out, exe)
		}
		return 1
	})
	procEnumChildWindows.Call(hwnd, cb, 0)
	return out
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

/* windowAppMatches 应用名是否命中窗口：顶层进程 exe 或 hosted 里的真实应用 exe 均可。 */
func windowAppMatches(w *Window, wantNoExt string) bool {
	if strings.TrimSuffix(normalizeApp(w.App), ".exe") == wantNoExt {
		return true
	}
	for _, h := range w.Hosted {
		if strings.TrimSuffix(normalizeApp(h), ".exe") == wantNoExt {
			return true
		}
	}
	return false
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
	wantTitle := strings.ToLower(strings.TrimSpace(title))
	if want == "" && wantTitle == "" {
		return Window{}, errors.New("app 不能为空（用 list_windows 查进程名，如 notepad.exe）")
	}
	wantNoExt := strings.TrimSuffix(want, ".exe")
	exact := func(w *Window) bool {
		return strings.ToLower(strings.TrimSpace(w.Title)) == wantTitle
	}
	wins := ListWindows()
	var best *Window
	for i := range wins {
		w := &wins[i]
		if want != "" && !windowAppMatches(w, wantNoExt) {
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
		if want == "" {
			return Window{}, fmt.Errorf("没找到标题包含 %q 的可见窗口（可先 computer action=list_windows 查看）", title)
		}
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

/*
FindWindowLoose 在 FindWindow 精确匹配失败后再做宽松匹配：app 名按前缀互含比
（如 calc → calculatorapp.exe），或 app 为空只按 window 标题。给 wait_for 用——
模型常凭启动命令猜应用名（start calc → calc.exe，实际是 calculatorapp.exe）。
*/
func FindWindowLoose(app, title string) (Window, error) {
	if w, err := FindWindow(app, title); err == nil {
		return w, nil
	}
	want := strings.TrimSuffix(normalizeApp(app), ".exe")
	wantTitle := strings.ToLower(strings.TrimSpace(title))
	var best *Window
	for _, w := range ListWindows() {
		if wantTitle != "" && !strings.Contains(strings.ToLower(w.Title), wantTitle) {
			continue
		}
		hit := false
		for _, name := range append([]string{w.App}, w.Hosted...) {
			n := strings.TrimSuffix(normalizeApp(name), ".exe")
			if n == want || (len(want) >= 3 && strings.HasPrefix(n, want)) || (len(n) >= 3 && strings.HasPrefix(want, n)) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		if best == nil || (w.Foreground && !best.Foreground) {
			ww := w
			best = &ww
		}
	}
	if best == nil {
		return Window{}, fmt.Errorf("没找到应用 %s 的可见窗口（可先 computer action=list_windows 查看当前窗口与应用名）", app)
	}
	return *best, nil
}

/*
	waitForeground 等目标窗口成为前台窗口（激活后 UWP 窗口要一小会儿才把焦点交到内容）。
	超时后还用 AttachThreadInput 绕过前台锁再试一次（Windows 只允许前台进程 / 最近输入者
	用 SetForegroundWindow 改前台）。
*/
func waitForeground(w Window, timeout time.Duration) bool {
	isFg := func() bool {
		fg, _, _ := procGetForegroundWindow.Call()
		if fg == 0 {
			return false
		}
		if fg == w.hwnd {
			return true
		}
		root, _, _ := procGetAncestor.Call(fg, gaRoot)
		return root == w.hwnd
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if isFg() {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	fg, _, _ := procGetForegroundWindow.Call()
	fgThread, _, _ := procGetWindowThreadProcessId.Call(fg, 0)
	curThread, _, _ := procGetCurrentThreadId.Call()
	attached := false
	if fgThread != 0 && fgThread != curThread {
		if r, _, _ := procAttachThreadInput.Call(curThread, fgThread, 1); r != 0 {
			attached = true
		}
	}
	procBringWindowToTop.Call(w.hwnd)
	procSetForegroundWindow.Call(w.hwnd)
	if attached {
		procAttachThreadInput.Call(curThread, fgThread, 0)
	}
	for i := 0; i < 12; i++ {
		if isFg() {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

/* Activate 把窗口恢复并切到前台（返回刷新后的窗口几何）。 */
func activate(w Window) Window {
	if v, _, _ := procIsIconic.Call(w.hwnd); v != 0 {
		procShowWindow.Call(w.hwnd, swRestore)
	} else {
		procShowWindow.Call(w.hwnd, swShow)
	}
	procSetForegroundWindow.Call(w.hwnd)
	waitForeground(w, 300*time.Millisecond)
	time.Sleep(60 * time.Millisecond)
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
Screenshot 截窗口当前内容：先用 PrintWindow 离屏渲染（PW_RENDERFULLCONTENT，不切前台、
被遮挡也能截）；渲染失败（全黑 / 最小化 / 特殊窗口）时回退到「激活窗口 + 屏幕区域 BitBlt」。
返回 PNG 与窗口几何。
*/
func Screenshot(app, title string) ([]byte, Window, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, err
	}
	if png, ok := captureWindow(w, false); ok {
		return png, w, nil
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	png, ok := captureWindow(w, true)
	if !ok {
		return nil, w, errors.New("截图失败（BitBlt 抓屏失败）")
	}
	return png, w, nil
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
		return nil, errors.New("离屏抓图失败（窗口不支持 PrintWindow 或已最小化）")
	}
	return img, nil
}

/* CaptureWin 按已解析的窗口句柄抓图（PNG）；离屏失败时回退激活窗口从屏幕抓取。 */
func CaptureWin(w Window) ([]byte, Window, error) {
	initDPI()
	var r rect
	procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	w.X, w.Y = int(r.Left), int(r.Top)
	w.Width, w.Height = int(r.Right-r.Left), int(r.Bottom-r.Top)
	if png, ok := captureWindow(w, false); ok {
		return png, w, nil
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	png, ok := captureWindow(w, true)
	if !ok {
		return nil, w, errors.New("截图失败（BitBlt 抓屏失败）")
	}
	return png, w, nil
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
Peek 纯离屏抓图（PrintWindow，不激活窗口、不抢焦点）。
与 Screenshot 不同：离屏失败直接报错，不回退前屏（用于等待画面稳定）。
*/
func Peek(app, title string) (*image.RGBA, Window, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, err
	}
	img, ok := captureImage(w, false)
	if !ok {
		return nil, w, errors.New("离屏抓图失败（窗口不支持 PrintWindow 或已最小化）")
	}
	return img, w, nil
}

/* Snapshot 抓窗口画面（RGBA）：离屏优先，失败回退前台抓屏（与 Screenshot 同）。 */
func Snapshot(app, title string) (*image.RGBA, Window, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, err
	}
	if img, ok := captureImage(w, false); ok {
		return img, w, nil
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	img, ok := captureImage(w, true)
	if !ok {
		return nil, w, errors.New("截图失败（BitBlt 抓屏失败）")
	}
	return img, w, nil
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

/* ── 真实输入（SendInput：先激活目标窗口，再发鼠标/键盘事件） ── */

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

	/* cuaInjectTag 是模型自己注入事件的 dwExtraInfo 标记：Esc 退出接管钩子据此放行，
	   不把模型发的 key esc 当成用户按 Esc 退出接管。 */
	cuaInjectTag = 0x455A4855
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
	ki.extraInfo = cuaInjectTag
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

const meAbsolute = 0x8000

/* sendMouseMoveAbs 向系统发送绝对坐标的鼠标移动输入事件（屏幕物理像素；四舍五入避免落点偏 1px）。 */
func sendMouseMoveAbs(x, y int) {
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	if sw == 0 || sh == 0 {
		procSetCursorPos.Call(uintptr(x), uintptr(y))
		return
	}
	dx := int32((x*65535 + int(sw)/2) / int(sw))
	dy := int32((y*65535 + int(sh)/2) / int(sh))
	var in input
	in.typ = inputMouse
	in.mi.dx, in.mi.dy = dx, dy
	in.mi.flags = meMove | meAbsolute
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

/*
	moveCursorTo 把光标移到屏幕物理像素 (x,y) 并确认到位：SendInput 绝对移动后查
	GetCursorPos，没到位重发（最多 3 次），仍不到位退 SetCursorPos。光标没走到位就按下去
	会点在旧位置上（漏点）。
*/
func moveCursorTo(x, y int) {
	for i := 0; i < 3; i++ {
		sendMouseMoveAbs(x, y)
		time.Sleep(12 * time.Millisecond)
		var pt point
		r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		if r != 0 && int(pt.X) == x && int(pt.Y) == y {
			return
		}
	}
	procSetCursorPos.Call(uintptr(x), uintptr(y))
}

/* rootAt 返回屏幕坐标 (x,y) 处最上层窗口所属的顶层窗口句柄（无则 0）。 */
func rootAt(x, y int) uintptr {
	ptVal := uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32
	child, _, _ := procWindowFromPoint.Call(ptVal)
	if child == 0 {
		return 0
	}
	root, _, _ := procGetAncestor.Call(child, gaRoot)
	if root == 0 {
		return child
	}
	return root
}

/* Click 在窗口截图坐标 (x,y) 处点击（button=left/right/middle，count 次）：激活窗口后 SendInput 真实点击。 */
func Click(app, title string, x, y int, button string, count int) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if count <= 0 {
		count = 1
	}
	down, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	w = activate(w)
	moveCursorTo(w.X+x, w.Y+y)
	/* 按下前确认这一点确实落在目标窗口上：被别的窗口/弹框挡住时别默默点空 */
	if root := rootAt(w.X+x, w.Y+y); root != 0 && root != w.hwnd {
		return fmt.Errorf("点击位置 (%d,%d) 被别的窗口遮挡（命中的是 %q）——先处理遮挡它的窗口再试", x, y, windowText(root))
	}
	time.Sleep(70 * time.Millisecond) // 悬停/命中就位：UWP 按钮的 hover 与指针进入先于按下
	for i := 0; i < count; i++ {
		sendMouse(down, 0)
		time.Sleep(30 * time.Millisecond)
		sendMouse(up, 0)
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}

/* Drag 从 (x1,y1) 拖到 (x2,y2)（截图坐标）：激活窗口后 SendInput 按住—移动—松开。 */
func Drag(app, title string, x1, y1, x2, y2 int, button string) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	down, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	w = activate(w)
	moveCursorTo(w.X+x1, w.Y+y1)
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

/* Scroll 在 (x,y) 处滚轮：amount 为正向上滚、负向下滚（单位=格/notch，Windows 一格 120）。 */
func Scroll(app, title string, x, y, amount int) error {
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
	w = activate(w)
	if x >= 0 && y >= 0 {
		moveCursorTo(w.X+x, w.Y+y)
		time.Sleep(30 * time.Millisecond)
	}
	for i := 0; i < amount; i++ {
		sendMouse(meWheel, uint32(int32(dir*wheelNotches)))
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

/* Type 把文本逐字输入到窗口（Unicode 注入，不受输入法/键盘布局影响；
 = 回车）：激活窗口后 SendInput。 */
func Type(app, title, text string) error {
	if text == "" {
		return errors.New("text 不能为空")
	}
	w, err := FindWindow(app, title)
	if err != nil {
		return err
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

/* Key 按下组合键，如 "enter"、"tab"、"ctrl+a"、"ctrl+shift+s"、"alt+f4"：激活窗口后 SendInput。 */
func Key(app, title string, keys string) error {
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
