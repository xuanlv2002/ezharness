/*
魔法看板·电脑操作（computer use）——core 侧门面：实现 tools.CuaIO。

执行层在 internal/cua（Windows 原生系统调用：窗口枚举/激活/截图/输入/UIA/OCR），
这里负责工具结果编排：截图落盘 workspace/cua/<app>-<时间戳>.png 并走
image_loading 请求标记转成持久化图片消息（与共享浏览器截图同一套路），
动作自带回执（命中目标 + 动作前后像素差异，后台无变化自动切前台重试一次），
其余动作返回一句人读结果。服务无状态，换代不重建。
*/
package service

import (
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ezharness/core/internal/cua"
	"ezharness/core/internal/tools"
)

/* normalizeCuaApps 归一电脑操作应用白名单：去空白、小写、去重、跳过空项。 */
func normalizeCuaApps(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		v := strings.ToLower(strings.TrimSpace(s))
		if v == "" {
			continue
		}
		if slices.Contains(out, v) {
			continue
		}
		out = append(out, v)
	}
	return out
}

/* nonNilStrings 把 nil 切片归一为空切片（JSON null → []）。 */
func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

/* CuaService 是电脑操作门面（实现 tools.CuaIO）。 */
type CuaService struct {
	mu         sync.Mutex
	shotDir    string
	seesImages func() bool
	bgBad      map[string]bool // 已实测后台无效的应用（自动回退成功后记住，后续直接前台）
}

/* NewCuaService 构造（workDir 为 agent 工作区，截图落 workspace/cua）。 */
func NewCuaService(workDir string) *CuaService {
	return &CuaService{shotDir: filepath.Join(workDir, "cua"), bgBad: map[string]bool{}}
}

/* bgKnownBad 该应用是否已实测过后台无效。 */
func (s *CuaService) bgKnownBad(app string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bgBad[cuaSafeName(app)]
}

/* markBgBad 记住某应用后台无效（后续直接前台，不再白试一次）。 */
func (s *CuaService) markBgBad(app string) {
	s.mu.Lock()
	s.bgBad[cuaSafeName(app)] = true
	s.mu.Unlock()
}

/* Supported 返回当前平台是否支持电脑操作。 */
func (s *CuaService) Supported() bool { return cua.Supported() }

/* SetVisionProbe 注入主模型视觉判定（Assemble 时调用，截图返回形态实时裁决）。 */
func (s *CuaService) SetVisionProbe(fn func() bool) {
	s.mu.Lock()
	s.seesImages = fn
	s.mu.Unlock()
}

/* ModelSeesImages 主模型是否多模态。 */
func (s *CuaService) ModelSeesImages() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seesImages != nil && s.seesImages()
}

/* cuaWinView 是列给模型的窗口视图（不含内部句柄）。 */
type cuaWinView struct {
	App        string `json:"app"`
	Title      string `json:"title"`
	PID        uint32 `json:"pid"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	W          int    `json:"w"`
	H          int    `json:"h"`
	Foreground bool   `json:"foreground,omitempty"`
	Minimized  bool   `json:"minimized,omitempty"`
	Dialog     bool   `json:"dialog,omitempty"`
	Class      string `json:"class,omitempty"`
}

/* ListWindows 列出可见顶层窗口（JSON 数组；最多 40 条，前台优先）。 */
func (s *CuaService) ListWindows() (string, error) {
	wins := cua.ListWindows()
	const maxList = 40
	if len(wins) > maxList {
		wins = wins[:maxList]
	}
	out := make([]cuaWinView, 0, len(wins))
	for _, w := range wins {
		out = append(out, cuaWinView{App: w.App, Title: w.Title, PID: w.PID, X: w.X, Y: w.Y, W: w.Width, H: w.Height, Foreground: w.Foreground, Minimized: w.Minimized, Dialog: w.Dialog, Class: w.Class})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func cuaSafeName(app string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, strings.ToLower(app))
}

/* savePNG 把 PNG 字节落盘 workspace/cua/<prefix>-<时间戳>.png，返回斜杠路径。 */
func (s *CuaService) savePNG(app, prefix string, png []byte) (string, error) {
	if err := os.MkdirAll(s.shotDir, 0o755); err != nil {
		return "", fmt.Errorf("创建截图目录失败: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(s.shotDir, fmt.Sprintf("%s-%s%d.png", cuaSafeName(app), prefix, time.Now().UnixMilli())))
	if err != nil {
		path = filepath.Join(s.shotDir, fmt.Sprintf("%s-%s%d.png", cuaSafeName(app), prefix, time.Now().UnixMilli()))
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return "", fmt.Errorf("截图落盘失败: %w", err)
	}
	return filepath.ToSlash(path), nil
}

/* modeNote 给工具结果标注操作方式：后台（不抢焦点）还是前台（真实鼠标键盘）。 */
func modeNote(background bool) string {
	if background {
		return "（后台模式）"
	}
	return "（前台模式）"
}

/*
Do 是 computer 的全部动作统一入口（req.Action 已在 tools 层校验）。
*/
func (s *CuaService) Do(req tools.CuaRequest) (string, error) {
	switch req.Action {
	case "activate":
		return s.doActivate(req)
	case "screenshot":
		return s.doScreenshot(req)
	case "screen":
		return s.doScreen(req)
	case "elements":
		return s.doElements(req)
	case "wait_for":
		return s.doWaitFor(req)
	case "ocr":
		return s.doOCR(req)
	case "clipboard_get":
		return s.doClipboardGet()
	case "clipboard_set":
		return s.doClipboardSet(req)
	case "type":
		return s.doType(req)
	case "key":
		return s.doKey(req)
	case "scroll":
		return s.doScroll(req)
	case "hover":
		return s.doHover(req)
	case "click":
		return s.doClick(req)
	case "drag":
		return s.doDrag(req)
	case "mouse_down":
		return s.doMouseDown(req)
	case "mouse_move":
		return s.doMouseMove(req)
	case "mouse_up":
		return s.doMouseUp(req)
	}
	return "", fmt.Errorf("未知 action %q", req.Action)
}

/*
preflight 后台预判：返回应改写的后台标记与说明。
  - 窗口类属于典型自绘/MFC 应用（Afx:/Chrome_WidgetWin/MSPaintApp 等）→ 直接前台；
  - 该应用已在本服务内实测过后台无效 → 直接前台。
*/
func (s *CuaService) preflight(req *tools.CuaRequest) string {
	if !req.Background {
		return ""
	}
	if s.bgKnownBad(req.App) {
		req.Background = false
		return "（已记住该应用后台无效，直接前台执行）"
	}
	w, err := cua.FindWindow(req.App, req.Window)
	if err != nil {
		return ""
	}
	if cua.SelfDrawnClass(w.Class) {
		req.Background = false
		return fmt.Sprintf("（窗口类 %s 为自绘/MFC 窗口，后台消息不可靠，直接前台执行）", w.Class)
	}
	return ""
}

/* ── 基础动作（无回执） ── */

func (s *CuaService) doActivate(req tools.CuaRequest) (string, error) {
	w, err := cua.ActivateApp(req.App, req.Window)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已把窗口切到前台：%s（%s，%dx%d）", w.Title, w.App, w.Width, w.Height), nil
}

/*
doScreenshot 截图，PNG 落盘 workspace/cua/<app>-<时间戳>.png。background=true 时
用 PrintWindow 离屏渲染（不切前台、被遮挡也能截；失败自动回退前台抓屏）。
主模型有视觉时返回 image_loading 请求标记（filetools 的 OnLoop 转成图片消息）；
无视觉则返回路径文字引导。
*/
func (s *CuaService) doScreenshot(req tools.CuaRequest) (string, error) {
	png, w, usedBg, err := cua.Screenshot(req.App, req.Window, req.Background)
	if err != nil {
		return "", err
	}
	path, err := s.savePNG(w.App, "", png)
	if err != nil {
		return "", err
	}
	mode := "后台离屏渲染，未切换前台"
	if !usedBg {
		mode = "前台抓屏（已切到前台）"
	}
	kind := ""
	if w.Dialog {
		kind = "，对话框窗口"
	}
	note := strings.TrimSpace(req.Note)
	head := fmt.Sprintf("[窗口 %s（%s%s）截图 %dx%d 已生成（%s）；坐标原点 (0,0) 在图片左上角]",
		w.Title, w.App, kind, w.Width, w.Height, mode)
	if note != "" {
		head += "\n看图目的：" + note
	}
	if !s.ModelSeesImages() {
		return head + "\n已保存至 " + path + "；当前模型无多模态能力，如需识别请在设置·模型为主模型勾选\"支持视觉\"", nil
	}
	return head + "\n" + imageLoadingMarker(path, note), nil
}

/* doScreen 截整个桌面（虚拟屏幕），多窗口/多层对话框并存时用。 */
func (s *CuaService) doScreen(req tools.CuaRequest) (string, error) {
	png, sr, err := cua.ScreenShot()
	if err != nil {
		return "", err
	}
	path, err := s.savePNG("screen", "", png)
	if err != nil {
		return "", err
	}
	note := strings.TrimSpace(req.Note)
	head := fmt.Sprintf("[整屏截图 %dx%d 已生成（屏幕原点 %d,%d；图片左上角=屏幕左上角，坐标为此屏幕物理像素）]", sr.W, sr.H, sr.X, sr.Y)
	if note != "" {
		head += "\n看图目的：" + note
	}
	if !s.ModelSeesImages() {
		return head + "\n已保存至 " + path + "；当前模型无多模态能力", nil
	}
	return head + "\n" + imageLoadingMarker(path, note), nil
}

/* ── 元素与等待 ── */

func (s *CuaService) doElements(req tools.CuaRequest) (string, error) {
	max := req.Max
	if max <= 0 {
		max = 200
	}
	elems, w, err := cua.Elements(req.App, req.Window, max, req.Role, req.Name)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(elems)
	head := fmt.Sprintf("窗口 %s（%s，%dx%d）UIA 元素 %d 个（坐标为窗口截图坐标，可直接作为 x/y 或 role/name 定位用）：",
		w.Title, w.App, w.Width, w.Height, len(elems))
	return head + "\n" + string(b), nil
}

func (s *CuaService) doWaitFor(req tools.CuaRequest) (string, error) {
	cond := strings.ToLower(strings.TrimSpace(req.Condition))
	if cond == "" {
		cond = "window"
	}
	timeout := req.TimeoutMs
	if timeout <= 0 {
		timeout = 5000
	}
	if timeout > 30000 {
		timeout = 30000
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Millisecond)
	const poll = 150 * time.Millisecond
	switch cond {
	case "window":
		for {
			if w, err := cua.FindWindow(req.App, req.Window); err == nil {
				return fmt.Sprintf("条件满足：窗口已出现 %s（%s，%dx%d，用时 %dms）", w.Title, w.App, w.Width, w.Height, timeout-int(time.Until(deadline).Milliseconds())), nil
			}
			if time.Now().After(deadline) {
				return "", fmt.Errorf("等待窗口出现超时（%dms）：没找到应用 %s 的可见窗口（可 list_windows 查看）", timeout, req.App)
			}
			time.Sleep(poll)
		}
	case "window_gone":
		for {
			if _, err := cua.FindWindow(req.App, req.Window); err != nil {
				return fmt.Sprintf("条件满足：窗口已消失（用时 %dms）", timeout-int(time.Until(deadline).Milliseconds())), nil
			}
			if time.Now().After(deadline) {
				return "", fmt.Errorf("等待窗口消失超时（%dms）", timeout)
			}
			time.Sleep(poll)
		}
	case "element":
		for {
			e, _, w, err := cua.FindElement(req.App, req.Window, req.Role, req.Name)
			if err == nil {
				b, _ := json.Marshal(e)
				return fmt.Sprintf("条件满足：元素可用（用时 %dms）%s\n%s", timeout-int(time.Until(deadline).Milliseconds()), w.Title, string(b)), nil
			}
			if time.Now().After(deadline) {
				return "", fmt.Errorf("等待元素可用超时（%dms，role=%q name=%q）；可先用 action=elements 看当前有哪些元素", timeout, req.Role, req.Name)
			}
			time.Sleep(poll)
		}
	case "stable":
		var prev *image.RGBA
		start := time.Now()
		for {
			img, _, err := cua.Peek(req.App, req.Window)
			if err != nil {
				// 离屏不可用时退到前台抓屏
				img, _, _, err = cua.Snapshot(req.App, req.Window, false)
				if err != nil {
					if time.Now().After(deadline) {
						return "", fmt.Errorf("等待画面稳定超时（%dms）：抓图失败 %v", timeout, err)
					}
					time.Sleep(poll)
					continue
				}
			}
			if prev != nil {
				ch := cua.Diff(prev, img)
				if !ch.Changed() && img.Rect.Dx() == prev.Rect.Dx() && img.Rect.Dy() == prev.Rect.Dy() {
					return fmt.Sprintf("条件满足：画面已稳定（连续两帧像素一致，用时 %dms）", time.Since(start).Milliseconds()), nil
				}
			}
			prev = img
			if time.Now().After(deadline) {
				return "", fmt.Errorf("等待画面稳定超时（%dms）：画面仍在变化", timeout)
			}
			time.Sleep(poll)
		}
	}
	return "", fmt.Errorf("未知 condition %q（window/window_gone/element/stable）", req.Condition)
}

/* ── 剪贴板 ── */

func (s *CuaService) doClipboardGet() (string, error) {
	txt, err := cua.ClipboardGet()
	if err != nil {
		return "", err
	}
	if txt == "" {
		return "剪贴板当前没有文本（或为空）", nil
	}
	runes := []rune(txt)
	suffix := ""
	if len(runes) > 4000 {
		txt = string(runes[:4000])
		suffix = fmt.Sprintf("\n（已截断，原长 %d 字符）", len(runes))
	}
	return fmt.Sprintf("剪贴板文本（%d 字符）：\n%s%s", len(runes), txt, suffix), nil
}

func (s *CuaService) doClipboardSet(req tools.CuaRequest) (string, error) {
	if err := cua.ClipboardSet(req.Text); err != nil {
		return "", err
	}
	return fmt.Sprintf("已把 %d 个字符写入系统剪贴板（下一步可 key ctrl+v 粘贴到目标窗口）", len([]rune(req.Text))), nil
}

/* ── 动作回执基础设施 ── */

/*
receiptEnv 是一次改状态动作的对比环境：动作前离屏画面（拿不到则为 nil）与窗口几何。
*/
type receiptEnv struct {
	before *image.RGBA
	win    cua.Window
	peekOK bool
}

func (s *CuaService) envBefore(req tools.CuaRequest) receiptEnv {
	w, err := cua.FindWindow(req.App, req.Window)
	if err != nil {
		return receiptEnv{}
	}
	img, err := cua.PeekWin(w)
	if err != nil {
		return receiptEnv{win: w}
	}
	return receiptEnv{before: img, win: w, peekOK: true}
}

/*
	diffAgainstBefore 抓动作后画面并与 before 对比；返回回执片段与是否发生实质变化（peek 失败时 changed=false, ok=false）。

动作后按同一个窗口句柄抓图（不重新按标题找窗口：对话框可能已关闭或标题变了）。
*/
func (s *CuaService) diffAgainstBefore(req tools.CuaRequest, env receiptEnv) (frag string, changed bool, ok bool) {
	time.Sleep(120 * time.Millisecond)
	if !env.peekOK {
		return "（无法离屏抓图，未做像素对比，建议 screenshot 确认）", false, false
	}
	after, err := cua.PeekWin(env.win)
	if err != nil {
		return "（窗口已关闭或无法离屏抓图，未做像素对比，建议 screenshot 确认）", false, false
	}
	ch := cua.Diff(env.before, after)
	if !ch.SameSize {
		// 窗口尺寸变化（新建/关闭对话框等）：不抓散张无关的前后图，只报事实
		return fmt.Sprintf("画面尺寸变化（%dx%d → %dx%d，窗口大小或对话框变化）", env.before.Rect.Dx(), env.before.Rect.Dy(), after.Rect.Dx(), after.Rect.Dy()), true, true
	}
	if !ch.Changed() {
		return "画面无变化（0 像素变化）", false, true
	}
	beforePNG, e1 := cua.EncodePNG(env.before)
	afterPNG, e2 := cua.EncodePNG(after)
	paths := ""
	if e1 == nil && e2 == nil {
		p1, _ := s.savePNG(req.App, "receipt-before-", beforePNG)
		p2, _ := s.savePNG(req.App, "receipt-after-", afterPNG)
		if p1 != "" && p2 != "" {
			paths = fmt.Sprintf("；前后图 %s | %s", p1, p2)
		}
	}
	return fmt.Sprintf("画面变化 %.2f%%（%d 像素，变化区域 x=%d y=%d %dx%d）%s", ch.Ratio, ch.ChangedPixels, ch.X, ch.Y, ch.W, ch.H, paths), true, true
}

/* hitFrag 命中测试回执：按动作前解析的窗口句柄做命中测试（动作后对话框可能已关闭）。 */
func hitFrag(env receiptEnv, x, y int) string {
	hit := cua.HitTestWin(env.win, x, y)
	target := fmt.Sprintf("窗口「%s」(%s class=%s)", hit.TopTitle, hit.TopApp, hit.TopClass)
	if hit.ChildClass != "" && hit.ChildClass != hit.TopClass {
		target += fmt.Sprintf(" 子控件 class=%s", hit.ChildClass)
	}
	if !hit.SameWindow {
		target += "（⚠ 该点不属于目标窗口，可能被其他窗口遮挡）"
	}
	return "命中：" + target
}

/*
mutate 执行一次会改变状态的鼠标/键盘动作并生成回执：
步骤 = 动作前离屏抓图 → 执行（后台/前台）→ 动作后抓图求像素差异 →
后台模式且画面无变化时自动切前台重试一次 → 输出「命中 + 变化 + 前后图路径」。
point 非 nil 时附加命中测试（x,y 为窗口截图坐标）。
allowRetry=false 用于鼠标原子动作的中间步骤（不能重复按下/松开）。
*/
func (s *CuaService) mutate(req tools.CuaRequest, desc string, point *int2, allowRetry bool, run func(bg bool) error) (string, error) {
	pre := s.preflight(&req)
	env := s.envBefore(req)
	if err := run(req.Background); err != nil {
		return "", err
	}
	frag, changed, ok := s.diffAgainstBefore(req, env)
	prefix := desc + pre + modeNote(req.Background)
	hint := ""
	if req.Background && ok && !changed && allowRetry {
		// 后台操作画面无变化：自动切前台重试一次（对自绘应用后台消息无效的兜底）
		if err := run(false); err != nil {
			return "", err
		}
		frag2, changed2, _ := s.diffAgainstBefore(req, env)
		prefix = desc + "（后台模式，画面无变化 → 已自动切前台重试一次）"
		frag = "前台重试后：" + frag2
		if changed2 {
			s.markBgBad(req.App) // 实测后台无效：后续对该应用直接前台
			frag += "（之后对该应用直接前台执行）"
		} else {
			hint = "\n提示：切前台重试后画面仍无变化——该应用可能不响应模拟输入（自绘/需要真实交互），或该操作本身不改变画面；请 screenshot 确认后再决定下一步。"
		}
	} else if req.Background && !ok && allowRetry {
		hint = "\n提示：无法离屏抓图，未做自动回退判定；如怀疑后台无效，请传 background=false 重试或 screenshot 确认。"
	}
	parts := []string{"已" + prefix}
	if point != nil {
		if h := hitFrag(env, point.x, point.y); h != "" {
			parts = append(parts, h)
		}
	}
	parts = append(parts, "回执："+frag)
	return strings.Join(parts, "；") + hint, nil
}

/* int2 是窗口截图坐标点。 */
type int2 struct{ x, y int }

/* resolvePoint 若 req 给了 role/name 则用 UIA 元素中心替换坐标，返回坐标来源说明。 */
func resolvePoint(req *tools.CuaRequest) (string, error) {
	if req.Role == "" && req.Name == "" {
		return "", nil
	}
	e, _, _, err := cua.FindElement(req.App, req.Window, req.Role, req.Name)
	if err != nil {
		return "", err
	}
	cx, cy := e.Center()
	req.X, req.Y = cx, cy
	return fmt.Sprintf("（元素定位 role=%s name=%q → 中心 %d,%d）", e.Role, e.Name, cx, cy), nil
}

/* ── 带回执的动作 ── */

func (s *CuaService) doClick(req tools.CuaRequest) (string, error) {
	src, err := resolvePoint(&req)
	if err != nil {
		return "", err
	}
	if req.Count <= 0 {
		req.Count = 1
	}
	if req.Button == "" {
		req.Button = "left"
	}
	desc := fmt.Sprintf("在 %s 窗口坐标 (%d,%d) 用 %s 键点击 %d 次%s", req.App, req.X, req.Y, req.Button, req.Count, src)
	pt := &int2{req.X, req.Y}
	return s.mutate(req, desc, pt, true, func(bg bool) error {
		return cua.Click(req.App, req.Window, req.X, req.Y, req.Button, req.Count, bg)
	})
}

func (s *CuaService) doDrag(req tools.CuaRequest) (string, error) {
	src, err := resolvePoint(&req)
	if err != nil {
		return "", err
	}
	if req.Button == "" {
		req.Button = "left"
	}
	desc := fmt.Sprintf("在 %s 窗口从 (%d,%d) 拖到 (%d,%d)（%s 键）%s", req.App, req.X, req.Y, req.X2, req.Y2, req.Button, src)
	pt := &int2{req.X, req.Y}
	return s.mutate(req, desc, pt, true, func(bg bool) error {
		return cua.DragEx(req.App, req.Window, req.X, req.Y, req.X2, req.Y2, req.Button, req.Steps, req.DurationMs, bg)
	})
}

func (s *CuaService) doHover(req tools.CuaRequest) (string, error) {
	src, err := resolvePoint(&req)
	if err != nil {
		return "", err
	}
	desc := fmt.Sprintf("在 %s 窗口 (%d,%d) 悬停%s", req.App, req.X, req.Y, src)
	pt := &int2{req.X, req.Y}
	return s.mutate(req, desc, pt, true, func(bg bool) error {
		return cua.Hover(req.App, req.Window, req.X, req.Y, bg)
	})
}

func (s *CuaService) doMouseDown(req tools.CuaRequest) (string, error) {
	src, err := resolvePoint(&req)
	if err != nil {
		return "", err
	}
	if req.Button == "" {
		req.Button = "left"
	}
	desc := fmt.Sprintf("在 %s 窗口 (%d,%d) 按下 %s 键（原子动作 mouse_down）%s", req.App, req.X, req.Y, req.Button, src)
	pt := &int2{req.X, req.Y}
	return s.mutate(req, desc, pt, false, func(bg bool) error {
		return cua.MouseDown(req.App, req.Window, req.X, req.Y, req.Button, bg)
	})
}

func (s *CuaService) doMouseMove(req tools.CuaRequest) (string, error) {
	if req.Button == "" {
		req.Button = "left"
	}
	steps, dur := req.Steps, req.DurationMs
	if steps <= 0 {
		steps = 8
	}
	if dur <= 0 {
		dur = 120
	}
	desc := fmt.Sprintf("在 %s 窗口按住移动到 (%d,%d)（steps=%d duration_ms=%d）", req.App, req.X2, req.Y2, steps, dur)
	pt := &int2{req.X2, req.Y2}
	return s.mutate(req, desc, pt, false, func(bg bool) error {
		return cua.MouseMove(req.App, req.Window, req.X2, req.Y2, req.Button, req.Steps, req.DurationMs, bg)
	})
}

func (s *CuaService) doMouseUp(req tools.CuaRequest) (string, error) {
	src, err := resolvePoint(&req)
	if err != nil {
		return "", err
	}
	if req.Button == "" {
		req.Button = "left"
	}
	desc := fmt.Sprintf("在 %s 窗口 (%d,%d) 松开 %s 键（原子动作 mouse_up）%s", req.App, req.X, req.Y, req.Button, src)
	pt := &int2{req.X, req.Y}
	return s.mutate(req, desc, pt, false, func(bg bool) error {
		return cua.MouseUp(req.App, req.Window, req.X, req.Y, req.Button, bg)
	})
}

func (s *CuaService) doScroll(req tools.CuaRequest) (string, error) {
	desc := fmt.Sprintf("在 %s 窗口 (%d,%d) 滚动 %d 格", req.App, req.X, req.Y, req.Amount)
	pt := &int2{req.X, req.Y}
	return s.mutate(req, desc, pt, true, func(bg bool) error {
		return cua.Scroll(req.App, req.Window, req.X, req.Y, req.Amount, bg)
	})
}

func (s *CuaService) doType(req tools.CuaRequest) (string, error) {
	if req.Text == "" {
		return "", fmt.Errorf("text 不能为空")
	}
	desc := fmt.Sprintf("向 %s 窗口输入 %d 个字符", req.App, len([]rune(req.Text)))
	// type 的输入位置在焦点控件，不强做坐标命中测试；回执用画面变化判定
	run := func(bg bool) error {
		if err := cua.Type(req.App, req.Window, req.Text, bg); err != nil {
			return err
		}
		// 整个文本一次性发完后等画面刷新，避免逐字判定
		return nil
	}
	pre := s.preflight(&req)
	env := s.envBefore(req)
	if err := run(req.Background); err != nil {
		return "", err
	}
	frag, changed, ok := s.diffAgainstBefore(req, env)
	prefix := desc + pre + modeNote(req.Background)
	hint := ""
	if req.Background && ok && !changed {
		if err := run(false); err != nil {
			return "", err
		}
		frag2, changed2, _ := s.diffAgainstBefore(req, env)
		prefix = desc + "（后台模式，画面无变化 → 已自动切前台重试一次）"
		frag = "前台重试后：" + frag2
		if changed2 {
			s.markBgBad(req.App)
			frag += "（之后对该应用直接前台执行）"
		} else {
			hint = "\n提示：切前台重试后画面仍无变化——请 screenshot 确认或尝试先 click 聚焦编辑区。"
		}
	} else if req.Background && !ok {
		hint = "\n提示：无法离屏抓图，未做自动回退判定；如怀疑后台无效，请传 background=false 重试或 screenshot 确认。"
	}
	return fmt.Sprintf("已%s；回执：%s%s", prefix, frag, hint), nil
}

func (s *CuaService) doKey(req tools.CuaRequest) (string, error) {
	combo := strings.TrimSpace(req.Keys)
	if combo == "" {
		return "", fmt.Errorf("keys 不能为空（如 enter、ctrl+a、alt+f4）")
	}
	desc := fmt.Sprintf("向 %s 窗口发送按键 %s", req.App, combo)
	if req.Background && cua.KeyNeedsForeground(combo) {
		req.Background = false
		desc += "；带修饰键的组合键后台无效，已自动切前台执行"
	} else {
		desc += s.preflight(&req)
	}
	env := s.envBefore(req)
	if err := cua.Key(req.App, req.Window, combo, req.Background); err != nil {
		return "", err
	}
	frag, changed, ok := s.diffAgainstBefore(req, env)
	prefix := desc + modeNote(req.Background)
	hint := ""
	if req.Background && ok && !changed {
		if err := cua.Key(req.App, req.Window, combo, false); err != nil {
			return "", err
		}
		frag2, changed2, _ := s.diffAgainstBefore(req, env)
		prefix = desc + "（后台模式，画面无变化 → 已自动切前台重试一次）"
		frag = "前台重试后：" + frag2
		if changed2 {
			s.markBgBad(req.App)
			frag += "（之后对该应用直接前台执行）"
		} else {
			hint = "\n提示：切前台重试后画面仍无变化——可能该按键本就不改变画面（如方向键已到底），或应用不响应模拟输入；请 screenshot 确认。"
		}
	} else if req.Background && !ok {
		hint = "\n提示：无法离屏抓图，未做自动回退判定；如怀疑后台无效，请传 background=false 重试或 screenshot 确认。"
	}
	return fmt.Sprintf("已%s；回执：%s%s", prefix, frag, hint), nil
}

/* ── OCR ── */

func (s *CuaService) doOCR(req tools.CuaRequest) (string, error) {
	png, w, _, err := cua.Screenshot(req.App, req.Window, true)
	if err != nil {
		return "", err
	}
	path, err := s.savePNG(w.App, "ocr-", png)
	if err != nil {
		return "", err
	}
	res, err := cua.OCR(path, req.Lang)
	if err != nil {
		return "", err
	}
	if res.Error != "" {
		return "", fmt.Errorf("OCR 失败：%s", res.Error)
	}
	if len(res.Lines) == 0 {
		return fmt.Sprintf("窗口 %s（%s）截图 OCR 未识别到文字（%s，图片：%s）", w.Title, w.App, res.Lang, path), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "窗口 %s（%s）OCR 识别（语言 %s，共 %d 行，坐标为截图坐标；图片 %s）：", w.Title, w.App, res.Lang, len(res.Lines), path)
	for _, ln := range res.Lines {
		if len(ln.Words) == 0 {
			fmt.Fprintf(&b, "\n- %s", ln.Text)
			continue
		}
		minX, minY, maxX, maxY := ln.Words[0].X, ln.Words[0].Y, 0, 0
		for _, wd := range ln.Words {
			if wd.X < minX {
				minX = wd.X
			}
			if wd.Y < minY {
				minY = wd.Y
			}
			if wd.X+wd.W > maxX {
				maxX = wd.X + wd.W
			}
			if wd.Y+wd.H > maxY {
				maxY = wd.Y + wd.H
			}
		}
		fmt.Fprintf(&b, "\n- %s  [x=%d y=%d %dx%d]", ln.Text, minX, minY, maxX-minX, maxY-minY)
	}
	return b.String(), nil
}
