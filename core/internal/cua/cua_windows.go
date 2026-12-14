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
	procVkKeyScanW               = user32.NewProc("VkKeyScanW")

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
	App        string `json:"app"`  // 进程 exe 文件名（小写，如 notepad.exe）
	Title      string `json:"title"`
	PID        uint32 `json:"pid"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Width      int    `json:"w"`
	Height     int    `json:"h"`
	Foreground bool   `json:"foreground,omitempty"`
	Minimized  bool   `json:"minimized,omitempty"`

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
)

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
		out = append(out, Window{
			App: app, Title: title, PID: pid,
			X: int(r.Left), Y: int(r.Top), Width: w, Height: h,
			Foreground: hwnd == fg, Minimized: mn != 0, hwnd: hwnd,
		})
		return 1
	})
	procEnumWindows.Call(cb, 0)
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
同名多窗时：前台优先，其次面积最大。
*/
func FindWindow(app, title string) (Window, error) {
	want := normalizeApp(app)
	if want == "" {
		return Window{}, errors.New("app 不能为空（用 list_windows 查进程名，如 notepad.exe）")
	}
	wantNoExt := strings.TrimSuffix(want, ".exe")
	wantTitle := strings.ToLower(strings.TrimSpace(title))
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
		if best == nil || (w.Foreground && !best.Foreground) ||
			(w.Foreground == best.Foreground && w.Width*w.Height > best.Width*best.Height) {
			best = w
			continue
		}
	}
	if best == nil {
		return Window{}, fmt.Errorf("没找到应用 %s 的可见窗口（可先 computer action=list_windows 查看当前窗口与应用名）", app)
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

/* Screenshot 截窗口当前内容（先把窗口带到前台再抓屏），返回 PNG 字节与窗口几何。 */
func Screenshot(app, title string) ([]byte, Window, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, Window{}, err
	}
	w = activate(w)
	if w.Width <= 0 || w.Height <= 0 {
		return nil, w, errors.New("窗口尺寸为 0（可能被最小化或已关闭）")
	}
	ww, hh := w.Width, w.Height
	hdc, _, _ := procGetDC.Call(0)
	if hdc == 0 {
		return nil, w, errors.New("GetDC 失败")
	}
	defer procReleaseDC.Call(0, hdc)
	mem, _, _ := procCreateCompatibleDC.Call(hdc)
	if mem == 0 {
		return nil, w, errors.New("CreateCompatibleDC 失败")
	}
	defer procDeleteDC.Call(mem)
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(ww), uintptr(hh))
	if bmp == 0 {
		return nil, w, errors.New("CreateCompatibleBitmap 失败")
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	ok, _, _ := procBitBlt.Call(mem, 0, 0, uintptr(ww), uintptr(hh), hdc, uintptr(int32(w.X)), uintptr(int32(w.Y)), srcCopy|capCaptureBlt)
	procSelectObject.Call(mem, old)
	if ok == 0 {
		return nil, w, errors.New("BitBlt 抓屏失败")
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
		return nil, w, errors.New("GetDIBits 失败")
	}
	// BGRA（alpha 无意义）→ RGBA
	for i := 0; i+3 < len(buf); i += 4 {
		buf[i], buf[i+2] = buf[i+2], buf[i]
		buf[i+3] = 255
	}
	img := &image.RGBA{Pix: buf, Stride: ww * 4, Rect: image.Rect(0, 0, ww, hh)}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, w, err
	}
	return out.Bytes(), w, nil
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

/* Click 在窗口截图坐标 (x,y) 处点击（button=left/right/middle，count 次）。 */
func Click(app, title string, x, y int, button string, count int) error {
	content, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	down, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	if count <= 0 {
		count = 1
	}
	w := activate(content)
	sx, sy := w.X+x, w.Y+y
	procSetCursorPos.Call(uintptr(sx), uintptr(sy))
	time.Sleep(40 * time.Millisecond)
	for i := 0; i < count; i++ {
		sendMouse(down, 0)
		time.Sleep(25 * time.Millisecond)
		sendMouse(up, 0)
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}

/* Drag 从 (x1,y1) 拖到 (x2,y2)（截图坐标）。 */
func Drag(app, title string, x1, y1, x2, y2 int, button string) error {
	content, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	down, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	w := activate(content)
	procSetCursorPos.Call(uintptr(w.X+x1), uintptr(w.Y+y1))
	time.Sleep(60 * time.Millisecond)
	sendMouse(down, 0)
	time.Sleep(60 * time.Millisecond)
	const steps = 12
	for i := 1; i <= steps; i++ {
		x := w.X + x1 + (x2-x1)*i/steps
		y := w.Y + y1 + (y2-y1)*i/steps
		procSetCursorPos.Call(uintptr(x), uintptr(y))
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	sendMouse(up, 0)
	return nil
}

/*
	Scroll 在 (x,y) 处滚轮：amount 为正向上滚、负向下滚（单位=格/notch，

Windows 一格 120）。x,y 不传（都 ≥0 才移动光标）。
*/
func Scroll(app, title string, x, y, amount int) error {
	content, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if amount == 0 {
		return errors.New("amount 不能为 0（正=向上，负=向下）")
	}
	w := activate(content)
	if x >= 0 && y >= 0 {
		procSetCursorPos.Call(uintptr(w.X+x), uintptr(w.Y+y))
		time.Sleep(30 * time.Millisecond)
	}
	step := wheelNotches
	dir := 1
	if amount < 0 {
		dir = -1
		amount = -amount
	}
	for i := 0; i < amount; i++ {
		sendMouse(meWheel, uint32(int32(dir*step)))
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

/* Type 把文本逐字输入到窗口（Unicode 注入，不受输入法/键盘布局影响；\n = 回车）。 */
func Type(app, title, text string) error {
	if text == "" {
		return errors.New("text 不能为空")
	}
	content, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	activate(content)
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

/* Key 按下组合键，如 "enter"、"tab"、"ctrl+a"、"ctrl+shift+s"、"alt+f4"。 */
func Key(app, title, keys string) error {
	combo := strings.TrimSpace(keys)
	if combo == "" {
		return errors.New("keys 不能为空（如 enter、ctrl+a、alt+f4）")
	}
	content, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	parts := strings.Split(combo, "+")
	// "ctrl++" 之类少见，按空段过滤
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
	activate(content)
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
