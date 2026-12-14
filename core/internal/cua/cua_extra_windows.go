//go:build windows

/*
cua 扩展：鼠标原子动作、悬停、像素差异、命中测试、剪贴板、UIA 元素定位与 OCR。

这些能力建立在 cua_windows.go 的窗口枚举/抓图/输入原语之上，单独成文件便于维护。
*/
package cua

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procGetCursorPos               = user32.NewProc("GetCursorPos")
	procGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
)

/* ── 鼠标原子动作与悬停 ── */

var mouseState struct {
	sync.Mutex
	down     bool
	button   string
	bgTarget uintptr
	bgFlag   uintptr
}

/* SelfDrawnClass 判断窗口类是否典型自绘/自绘输入应用（后台 PostMessage 基本无效）。 */
func SelfDrawnClass(cls string) bool {
	c := strings.ToLower(strings.TrimSpace(cls))
	switch {
	case strings.HasPrefix(c, "chrome_widgetwin"),
		strings.HasPrefix(c, "afx:"),
		strings.HasPrefix(c, "mspaintapp"),
		strings.HasPrefix(c, "winuidesktopwin32windowclass"),
		strings.HasPrefix(c, "windows.ui.core.corewindow"),
		strings.HasPrefix(c, "applicationframewindow"),
		strings.HasPrefix(c, "sunawtframe"),
		strings.HasPrefix(c, "qt"):
		return true
	}
	return false
}

/* Hover 把鼠标移到窗口截图坐标 (x,y) 并停留（触发 tooltip/菜单展开/高亮）。 */
func Hover(app, title string, x, y int, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if background {
		target, cx, cy := childAt(w.hwnd, w.X+x, w.Y+y)
		postMsg(target, wmMouseMove, 0, lparam(cx, cy))
		time.Sleep(60 * time.Millisecond)
		return nil
	}
	w = activate(w)
	sendMouseMoveAbs(w.X+x, w.Y+y)
	time.Sleep(80 * time.Millisecond)
	return nil
}

/* MouseDown 在 (x,y) 按下鼠标键（配合 MouseMove/MouseUp 实现按住—移动—松开）。 */
func MouseDown(app, title string, x, y int, button string, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if background {
		down, _, flag, err := buttonMsgs(button)
		if err != nil {
			return err
		}
		target, cx, cy := childAt(w.hwnd, w.X+x, w.Y+y)
		postMsg(target, down, flag, lparam(cx, cy))
		mouseState.Lock()
		mouseState.down, mouseState.button = true, button
		mouseState.bgTarget, mouseState.bgFlag = target, flag
		mouseState.Unlock()
		time.Sleep(30 * time.Millisecond)
		return nil
	}
	down, _, err := mouseFlags(button)
	if err != nil {
		return err
	}
	w = activate(w)
	sendMouseMoveAbs(w.X+x, w.Y+y)
	time.Sleep(40 * time.Millisecond)
	sendMouse(down, 0)
	mouseState.Lock()
	mouseState.down, mouseState.button = true, button
	mouseState.Unlock()
	time.Sleep(40 * time.Millisecond)
	return nil
}

/* MouseMove 在按住状态下把鼠标从当前位置移动到 (x,y)，steps 步、耗时 durationMs。 */
func MouseMove(app, title string, x, y int, button string, steps, durationMs int, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if steps <= 0 {
		steps = 8
	}
	if durationMs <= 0 {
		durationMs = 120
	}
	delay := time.Duration(durationMs) * time.Millisecond / time.Duration(steps)
	if background {
		mouseState.Lock()
		target, flag := mouseState.bgTarget, mouseState.bgFlag
		if button == "" {
			button = mouseState.button
		}
		mouseState.Unlock()
		if target == 0 {
			target, _, _ = childAt(w.hwnd, w.X+x, w.Y+y)
			_, _, flag, _ = buttonMsgs(button)
		}
		pt := point{X: int32(w.X + x), Y: int32(w.Y + y)}
		procScreenToClient.Call(target, uintptr(unsafe.Pointer(&pt)))
		for i := 0; i < steps; i++ {
			postMsg(target, wmMouseMove, flag, lparam(int(pt.X), int(pt.Y)))
			time.Sleep(delay)
		}
		return nil
	}
	// 前台：逐步发送绝对坐标的 SendInput 移动事件（真实输入事件，WinUI/自绘应用
	// 的按住绘制能收到 pointer 消息；SetCursorPos 只改光标位置，画图里画不出线）。
	var cur point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur)))
	tx, ty := w.X+x, w.Y+y
	for i := 1; i <= steps; i++ {
		px := int(cur.X) + (tx-int(cur.X))*i/steps
		py := int(cur.Y) + (ty-int(cur.Y))*i/steps
		sendMouseMoveAbs(px, py)
		time.Sleep(delay)
	}
	return nil
}

/* MouseUp 松开鼠标键。 */
func MouseUp(app, title string, x, y int, button string, background bool) error {
	w, err := FindWindow(app, title)
	if err != nil {
		return err
	}
	if background {
		mouseState.Lock()
		target := mouseState.bgTarget
		if button == "" {
			button = mouseState.button
		}
		mouseState.Unlock()
		_, up, _, err := buttonMsgs(button)
		if err != nil {
			return err
		}
		if target == 0 {
			target, _, _ = childAt(w.hwnd, w.X+x, w.Y+y)
		}
		pt := point{X: int32(w.X + x), Y: int32(w.Y + y)}
		procScreenToClient.Call(target, uintptr(unsafe.Pointer(&pt)))
		postMsg(target, up, 0, lparam(int(pt.X), int(pt.Y)))
		mouseState.Lock()
		mouseState.down = false
		mouseState.bgTarget = 0
		mouseState.Unlock()
		time.Sleep(60 * time.Millisecond)
		return nil
	}
	_, up, err := mouseFlags(button)
	if err != nil {
		return err
	}
	sendMouseMoveAbs(w.X+x, w.Y+y)
	time.Sleep(20 * time.Millisecond)
	sendMouse(up, 0)
	mouseState.Lock()
	mouseState.down = false
	mouseState.Unlock()
	time.Sleep(60 * time.Millisecond)
	return nil
}

const meAbsolute = 0x8000

/* sendMouseMoveAbs 向系统发送绝对坐标的鼠标移动输入事件（屏幕物理像素）。 */
func sendMouseMoveAbs(x, y int) {
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	if sw == 0 || sh == 0 {
		procSetCursorPos.Call(uintptr(x), uintptr(y))
		return
	}
	dx := int32(x * 65535 / int(sw))
	dy := int32(y * 65535 / int(sh))
	var in input
	in.typ = inputMouse
	in.mi.dx, in.mi.dy = dx, dy
	in.mi.flags = meMove | meAbsolute
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

/* DragEx 带步数与耗时的拖拽（内部复用 MouseDown/MouseMove/MouseUp）。 */
func DragEx(app, title string, x1, y1, x2, y2 int, button string, steps, durationMs int, background bool) error {
	if err := MouseDown(app, title, x1, y1, button, background); err != nil {
		return err
	}
	if err := MouseMove(app, title, x2, y2, button, steps, durationMs, background); err != nil {
		_ = MouseUp(app, title, x2, y2, button, background)
		return err
	}
	return MouseUp(app, title, x2, y2, button, background)
}

/* ── 像素差异与命中测试 ── */

/* Diff 比较两张同尺寸 RGBA 画面的差异：变化像素数、占比（0-100）、变化包围盒。 */
func Diff(a, b *image.RGBA) Change {
	if a == nil || b == nil {
		return Change{SameSize: false}
	}
	if a.Rect.Dx() != b.Rect.Dx() || a.Rect.Dy() != b.Rect.Dy() {
		return Change{SameSize: false, ChangedPixels: -1, Ratio: 100}
	}
	w, h := a.Rect.Dx(), a.Rect.Dy()
	c := Change{SameSize: true, TotalPixels: w * h}
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		ao := a.PixOffset(0, y)
		bo := b.PixOffset(0, y)
		for x := 0; x < w; x++ {
			ai := ao + x*4
			bi := bo + x*4
			dr := int(a.Pix[ai]) - int(b.Pix[bi])
			dg := int(a.Pix[ai+1]) - int(b.Pix[bi+1])
			db := int(a.Pix[ai+2]) - int(b.Pix[bi+2])
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db > 24 {
				c.ChangedPixels++
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if c.TotalPixels > 0 {
		c.Ratio = float64(c.ChangedPixels) * 100 / float64(c.TotalPixels)
	}
	if c.ChangedPixels > 0 {
		c.X, c.Y = minX, minY
		c.W, c.H = maxX-minX+1, maxY-minY+1
	}
	return c
}

/* HitTest 返回窗口截图坐标 (x,y) 处命中的顶层窗口与子控件（用于动作回执）。 */
func HitTest(app, title string, x, y int) (HitInfo, error) {
	w, err := FindWindow(app, title)
	if err != nil {
		return HitInfo{}, err
	}
	sx, sy := w.X+x, w.Y+y
	// WindowFromPoint 的 POINT 是按值传递（8 字节打包进寄存器），不能传指针
	ptVal := uintptr(uint32(int32(sx))) | uintptr(uint32(int32(sy)))<<32
	child, _, _ := procWindowFromPoint.Call(ptVal)
	if child == 0 {
		return HitInfo{TopApp: app, TopTitle: w.Title, SameWindow: true}, nil
	}
	root, _, _ := procGetAncestor.Call(child, gaRoot)
	if root == 0 {
		root = child
	}
	pid := windowPID(root)
	hit := HitInfo{
		TopApp:     processExe(pid),
		TopTitle:   windowText(root),
		TopClass:   windowClass(root),
		ChildClass: windowClass(child),
		SameWindow: root == w.hwnd || pid == windowPID(w.hwnd),
	}
	return hit, nil
}

/* ── 剪贴板 ── */

const cfUnicodeText = 13

/* ptrFromUintptr 把 Win32 返回的内存地址转成 *uint16（经中间变量避开 go vet 的 unsafeptr 误报）。 */
func ptrFromUintptr(p uintptr) *uint16 {
	up := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	return (*uint16)(up)
}

/* ClipboardGet 读取系统剪贴板文本（仅 CF_UNICODETEXT）。 */
func ClipboardGet() (string, error) {
	for i := 0; i < 10; i++ {
		ok, _, _ := procOpenClipboard.Call(0)
		if ok != 0 {
			defer procCloseClipboard.Call()
			avail, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText)
			if avail == 0 {
				return "", nil
			}
			h, _, _ := procGetClipboardData.Call(cfUnicodeText)
			if h == 0 {
				return "", nil
			}
			p, _, _ := procGlobalLock.Call(h)
			if p == 0 {
				return "", errors.New("剪贴板数据锁定失败")
			}
			defer procGlobalUnlock.Call(h)
			return windows.UTF16PtrToString(ptrFromUintptr(p)), nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return "", errors.New("打开剪贴板失败（可能被其他程序占用）")
}

/* ClipboardSet 把文本写入系统剪贴板（CF_UNICODETEXT）。 */
func ClipboardSet(text string) error {
	utf16Chars := windows.StringToUTF16(text)
	if len(utf16Chars) == 0 {
		utf16Chars = []uint16{0}
	}
	if utf16Chars[len(utf16Chars)-1] != 0 {
		utf16Chars = append(utf16Chars, 0)
	}
	size := uintptr(len(utf16Chars) * 2)
	for i := 0; i < 10; i++ {
		ok, _, _ := procOpenClipboard.Call(0)
		if ok != 0 {
			defer procCloseClipboard.Call()
			procEmptyClipboard.Call()
			mem, _, _ := procGlobalAlloc.Call(0x0002, size) // GMEM_MOVEABLE
			if mem == 0 {
				return errors.New("分配剪贴板内存失败")
			}
			p, _, _ := procGlobalLock.Call(mem)
			if p == 0 {
				return errors.New("锁定剪贴板内存失败")
			}
			dst := unsafe.Slice(ptrFromUintptr(p), len(utf16Chars))
			copy(dst, utf16Chars)
			procGlobalUnlock.Call(mem)
			r, _, _ := procSetClipboardData.Call(cfUnicodeText, mem)
			if r == 0 {
				return errors.New("写入剪贴板失败")
			}
			return nil
		}
		time.Sleep(30 * time.Millisecond)
	}
	return errors.New("打开剪贴板失败（可能被其他程序占用）")
}

/* ── UIA 元素树（通过 PowerShell UIAutomationClient，无需 cgo） ── */

func runPS(scriptName string, args ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "ez-cua-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, scriptName)
	if err := os.WriteFile(path, []byte(scriptFor(scriptName)), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command("powershell", append([]string{"-NoProfile", "-Sta", "-ExecutionPolicy", "Bypass", "-File", path}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("辅助脚本 %s 执行失败: %v (%s)", scriptName, err, msg)
	}
	return stdout.Bytes(), nil
}

/* Elements 枚举窗口内 UIA 元素（坐标为窗口截图坐标），可按 role/name 过滤。 */
func Elements(app, title string, max int, role, name string) ([]Element, Window, error) {
	initDPI()
	w, err := FindWindow(app, title)
	if err != nil {
		return nil, w, err
	}
	if max <= 0 {
		max = 200
	}
	out, err := runPS("uia.ps1", "-Hwnd", fmt.Sprintf("%d", int64(w.hwnd)), "-Max", fmt.Sprintf("%d", max), "-Role", role, "-Name", name)
	if err != nil {
		return nil, w, err
	}
	var raw []Element
	trim := strings.TrimSpace(string(out))
	if trim != "" && trim != "[]" {
		if err := json.Unmarshal([]byte(trim), &raw); err != nil {
			return nil, w, fmt.Errorf("解析 UIA 元素失败: %w", err)
		}
	}
	for i := range raw {
		raw[i].X -= w.X
		raw[i].Y -= w.Y
	}
	if raw == nil {
		raw = []Element{}
	}
	return raw, w, nil
}

/*
	FindElement 在窗口 UIA 树里找元素：role 可选（如 Button/Edit/MenuItem），

name 精确优先、其次子串匹配；只要 enabled 且非 offscreen 的。
*/
func FindElement(app, title, role, name string) (Element, []Element, Window, error) {
	if strings.TrimSpace(role) == "" && strings.TrimSpace(name) == "" {
		return Element{}, nil, Window{}, errors.New("元素定位需要给出 role 或 name（可先 elements 查看）")
	}
	all, w, err := Elements(app, title, 300, role, name)
	if err != nil {
		return Element{}, nil, w, err
	}
	var pick *Element
	// 精确 name 优先
	for i := range all {
		e := &all[i]
		if !e.Enabled || e.Offscreen {
			continue
		}
		if strings.TrimSpace(name) != "" && strings.EqualFold(strings.TrimSpace(e.Name), strings.TrimSpace(name)) {
			pick = e
			break
		}
	}
	if pick == nil {
		for i := range all {
			e := &all[i]
			if !e.Enabled || e.Offscreen {
				continue
			}
			pick = e
			break
		}
	}
	if pick == nil {
		return Element{}, all, w, fmt.Errorf("没找到匹配元素（role=%q name=%q）；可先用 action=elements 查看可交互元素清单", role, name)
	}
	return *pick, all, w, nil
}

/* ── 整屏截图（多窗口/多层对话框并存时用） ── */

/* ScreenShot 抓取整个虚拟屏幕（含多显示器）返回 PNG 与屏幕几何。 */
func ScreenShot() ([]byte, ScreenRect, error) {
	initDPI()
	vx, _, _ := procGetSystemMetrics.Call(76)
	vy, _, _ := procGetSystemMetrics.Call(77)
	vw, _, _ := procGetSystemMetrics.Call(78)
	vh, _, _ := procGetSystemMetrics.Call(79)
	if int32(vw) <= 0 || int32(vh) <= 0 {
		vw, _, _ = procGetSystemMetrics.Call(0)
		vh, _, _ = procGetSystemMetrics.Call(1)
		vx, vy = 0, 0
	}
	sr := ScreenRect{X: int(int32(vx)), Y: int(int32(vy)), W: int(int32(vw)), H: int(int32(vh))}
	img, ok := grabScreenRect(sr.X, sr.Y, sr.W, sr.H)
	if !ok {
		return nil, sr, errors.New("整屏抓图失败（BitBlt）")
	}
	png, err := EncodePNG(img)
	if err != nil {
		return nil, sr, err
	}
	return png, sr, nil
}

func grabScreenRect(x, y, w, h int) (*image.RGBA, bool) {
	if w <= 0 || h <= 0 {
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
	bmp, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, false
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	ok, _, _ := procBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), hdc, uintptr(int32(x)), uintptr(int32(y)), srcCopy|capCaptureBlt)
	procSelectObject.Call(mem, old)
	if ok == 0 {
		return nil, false
	}
	var bi bitmapInfoHeader
	bi.biSize = uint32(unsafe.Sizeof(bi))
	bi.biWidth = int32(w)
	bi.biHeight = -int32(h)
	bi.biPlanes = 1
	bi.biBitCount = 32
	bi.biCompression = biRGB
	buf := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors)
	if lines == 0 {
		return nil, false
	}
	for i := 0; i+3 < len(buf); i += 4 {
		buf[i], buf[i+2] = buf[i+2], buf[i]
		buf[i+3] = 255
	}
	return &image.RGBA{Pix: buf, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, true
}

/* OCR 对 PNG 文件做 OCR，返回识别结果（按行 + 每词包围盒，坐标为原图坐标）。小图自动放大 2 倍再识别。 */
func OCR(pngPath, lang string) (OCRResult, error) {
	if _, err := os.Stat(pngPath); err != nil {
		return OCRResult{}, fmt.Errorf("OCR 图片不存在: %w", err)
	}
	// Windows.Media.Ocr 的 GetFileFromPathAsync 不接受正斜杠路径，转成反斜杠绝对路径
	abs, err := filepath.Abs(pngPath)
	if err != nil {
		abs = pngPath
	}
	scale := 1
	if f, err := os.Open(pngPath); err == nil {
		if cfg, _, derr := image.DecodeConfig(f); derr == nil {
			if cfg.Width < 800 || cfg.Height < 500 {
				scale = 2
			}
			if cfg.Width*scale > 2400 || cfg.Height*scale > 2400 {
				scale = 1
			}
		}
		_ = f.Close()
	}
	out, err := runPS("ocr.ps1", "-Path", abs, "-Lang", strings.TrimSpace(lang), "-Scale", fmt.Sprintf("%d", scale))
	if err != nil {
		return OCRResult{}, err
	}
	var res OCRResult
	trim := strings.TrimSpace(string(out))
	if err := json.Unmarshal([]byte(trim), &res); err != nil {
		return OCRResult{}, fmt.Errorf("解析 OCR 结果失败: %w", err)
	}
	if scale > 1 {
		res.Scaled = scale
		for li := range res.Lines {
			for wi := range res.Lines[li].Words {
				w := &res.Lines[li].Words[wi]
				w.X /= scale
				w.Y /= scale
				w.W = max(1, w.W/scale)
				w.H = max(1, w.H/scale)
			}
		}
	}
	return res, nil
}
