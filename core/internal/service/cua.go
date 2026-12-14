/*
魔法看板·电脑操作（computer use）——core 侧门面：实现 tools.CuaIO。

执行层在 internal/cua（Windows 原生系统调用：窗口枚举/激活/截图/输入），
这里负责工具结果编排：截图落盘 workspace/cua/<app>-<时间戳>.png 并走
image_loading 请求标记转成持久化图片消息（与共享浏览器截图同一套路），
其余动作返回一句人读结果。服务无状态，换代不重建。
*/
package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ezharness/core/internal/cua"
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
}

/* NewCuaService 构造（workDir 为 agent 工作区，截图落 workspace/cua）。 */
func NewCuaService(workDir string) *CuaService {
	return &CuaService{shotDir: filepath.Join(workDir, "cua")}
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
		out = append(out, cuaWinView{App: w.App, Title: w.Title, PID: w.PID, X: w.X, Y: w.Y, W: w.Width, H: w.Height, Foreground: w.Foreground, Minimized: w.Minimized})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

/* Activate 把应用窗口切到前台。 */
func (s *CuaService) Activate(app, window string) (string, error) {
	w, err := cua.ActivateApp(app, window)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已把窗口切到前台：%s（%s，%dx%d）", w.Title, w.App, w.Width, w.Height), nil
}

/*
Screenshot 截图：先切前台再抓窗口区域，PNG 落盘 workspace/cua/<app>-<时间戳>.png。
主模型有视觉时返回 image_loading 请求标记（filetools 的 OnLoop 转成图片消息）；
无视觉则返回路径文字引导。
*/
func (s *CuaService) Screenshot(app, window, note string) (string, error) {
	png, w, err := cua.Screenshot(app, window)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.shotDir, 0o755); err != nil {
		return "", fmt.Errorf("创建截图目录失败: %w", err)
	}
	safeApp := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, strings.ToLower(w.App))
	path, err := filepath.Abs(filepath.Join(s.shotDir, fmt.Sprintf("%s-%d.png", safeApp, time.Now().UnixMilli())))
	if err != nil {
		path = filepath.Join(s.shotDir, fmt.Sprintf("%s-%d.png", safeApp, time.Now().UnixMilli()))
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return "", fmt.Errorf("截图落盘失败: %w", err)
	}
	path = filepath.ToSlash(path)
	head := fmt.Sprintf("[窗口 %s（%s）截图 %dx%d 已生成；坐标原点 (0,0) 在图片左上角]",
		w.Title, w.App, w.Width, w.Height)
	if note = strings.TrimSpace(note); note != "" {
		head += "\n看图目的：" + note
	}
	if !s.ModelSeesImages() {
		return head + "\n已保存至 " + path + "；当前模型无多模态能力，如需识别请在设置·模型为主模型勾选\"支持视觉\"", nil
	}
	return head + "\n" + `<image_loading path="` + path + `" error="文件读取失败（可能已被删除或路径不对），图片未加载进上下文"/>`, nil
}

/* Click 点击窗口截图坐标 (x,y)。 */
func (s *CuaService) Click(app, window string, x, y int, button string, count int) (string, error) {
	if count <= 0 {
		count = 1
	}
	if button == "" {
		button = "left"
	}
	if err := cua.Click(app, window, x, y, button, count); err != nil {
		return "", err
	}
	return fmt.Sprintf("已在 %s 窗口坐标 (%d,%d) 用 %s 键点击 %d 次；结果不确定时再 screenshot 确认", app, x, y, button, count), nil
}

/* Drag 从 (x1,y1) 拖到 (x2,y2)。 */
func (s *CuaService) Drag(app, window string, x1, y1, x2, y2 int, button string) (string, error) {
	if button == "" {
		button = "left"
	}
	if err := cua.Drag(app, window, x1, y1, x2, y2, button); err != nil {
		return "", err
	}
	return fmt.Sprintf("已在 %s 窗口从 (%d,%d) 拖到 (%d,%d)（%s 键）", app, x1, y1, x2, y2, button), nil
}

/* Scroll 在 (x,y) 滚轮 amount 格（正=向上，负=向下）。 */
func (s *CuaService) Scroll(app, window string, x, y, amount int) (string, error) {
	if err := cua.Scroll(app, window, x, y, amount); err != nil {
		return "", err
	}
	return fmt.Sprintf("已在 %s 窗口 (%d,%d) 滚动 %d 格", app, x, y, amount), nil
}

/* Type 向窗口输入文本。 */
func (s *CuaService) Type(app, window, text string) (string, error) {
	if err := cua.Type(app, window, text); err != nil {
		return "", err
	}
	return fmt.Sprintf("已向 %s 窗口输入 %d 个字符", app, len([]rune(text))), nil
}

/* Key 发送组合键。 */
func (s *CuaService) Key(app, window, keys string) (string, error) {
	if err := cua.Key(app, window, keys); err != nil {
		return "", err
	}
	return fmt.Sprintf("已向 %s 窗口发送按键 %s", app, keys), nil
}
