/*
电脑操作（computer use）工具：computer（截图/点击/输入/滚动/UIA 元素定位……）。

权限不在这里判：调用先过 hooks.CuaGate（装配层按电脑操作页允许访问规则
判定，未加白/未授权时弹确认卡阻塞，同意后把应用记入本会话
已授权列表）。本文件只做两件事：平台/模型能力判定（不支持时返回
「当前不支持 compute use」），以及把动作分派给执行层。

后台/前台两种操作方式（参数 background，默认 true）：
  - 后台：screenshot 用 PrintWindow 离屏渲染，click/drag/scroll/type/key 用
    PostMessage 发窗口消息——不切前台、不动鼠标、不抢用户焦点；
    对采用自绘输入的应用（Chromium/Electron 等）后台消息可能不生效。
  - 前台：激活窗口 + 真实鼠标键盘（SendInput）——任何应用都生效，但会切前台。
    带修饰键的组合键（ctrl+a 等）后台无效，自动切前台执行（不用手动传 background=false）。
  - 动作自带回执：命中窗口/控件 + 动作前后像素差异（before/after PNG 落盘）；
    后台无变化会自动切前台重试一次并在回执说明。
*/
package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xuanlv2002/ezloop/types"
)

/*
CuaRequest 是一次电脑操作的参数（tools -> service -> cua 执行层）。
坐标一律以 screenshot 返回图片的像素为准。
*/
type CuaRequest struct {
	Action     string
	App        string
	Window     string
	X, Y       int
	X2, Y2     int
	Button     string
	Count      int
	Text       string
	Keys       string
	Amount     int
	Note       string
	Background bool
	Steps      int
	DurationMs int
	Role       string
	Name       string
	Condition  string
	TimeoutMs  int
	Lang       string
	Max        int
}

/*
CuaIO 是电脑操作执行层的能力面（service.CuaService 实现）。

app 是目标应用 exe 名（如 notepad.exe）；window 是可选的窗口标题子串。
坐标一律以 screenshot 返回图片的像素为准。background=true 走后台（不抢焦点），
false 走前台（SendInput）。
*/
type CuaIO interface {
	Supported() bool
	ListWindows() (string, error)
	Do(req CuaRequest) (string, error)
}

/*
	ComputerActions：computer 工具的全部 action，与 switch 分支同源维护；

安全策略表的键必须与之一一对应（TestToolRulesCoverActions 校验）。
*/
var ComputerActions = []string{
	"list_windows", "activate", "screenshot", "screen", "click", "drag", "scroll", "hover",
	"type", "key", "mouse_down", "mouse_move", "mouse_up",
	"clipboard_get", "clipboard_set", "elements", "wait_for", "ocr",
}

type computerArgs struct {
	Action     string `json:"action" desc:"动作：list_windows 列窗口 / activate 切前台 / screenshot 截窗口 / screen 整屏截图 / click 点击 / drag 拖拽 / scroll 滚轮 / hover 悬停 / type 输入 / key 组合键 / mouse_down 按下 / mouse_move 移动 / mouse_up 松开 / clipboard_get 读剪贴板 / clipboard_set 写剪贴板 / elements 列 UIA 元素 / wait_for 条件等待 / ocr 识别截图文字"`
	App        string `json:"app,omitempty" desc:"目标应用 exe 名(如 notepad.exe;list_windows 可查);除 list_windows、screen、clipboard_get、clipboard_set 外必填"`
	Window     string `json:"window,omitempty" desc:"可选:窗口标题子串(同一应用多个窗口时挑目标;同进程有模态对话框时自动指向对话框)"`
	X          int    `json:"x,omitempty" desc:"screenshot 图片上的像素坐标(左上角 0,0):click/scroll/hover/mouse_* 的位置;drag 起点 x"`
	Y          int    `json:"y,omitempty" desc:"同 x 的 y 坐标"`
	X2         int    `json:"x2,omitempty" desc:"drag/mouse_move:终点 x"`
	Y2         int    `json:"y2,omitempty" desc:"drag/mouse_move:终点 y"`
	Button     string `json:"button,omitempty" desc:"click/drag/hover/mouse_*:left(默认)/right/middle"`
	Count      int    `json:"count,omitempty" desc:"click:点击次数(默认 1;双击给 2)"`
	Text       string `json:"text,omitempty" desc:"type:要输入的文本(\\n 换行);clipboard_set:要写入剪贴板的文本"`
	Keys       string `json:"keys,omitempty" desc:"key:组合键,如 enter、tab、ctrl+a、ctrl+shift+s、alt+f4"`
	Amount     int    `json:"amount,omitempty" desc:"scroll:滚动格数(正=向上,负=向下)"`
	Note       string `json:"note,omitempty" desc:"screenshot/screen:这次看图要确认什么(screenshot 必填；screen 强烈建议填)"`
	Reason     string `json:"reason,omitempty" desc:"可选:一句话说明这步操作的目的(展示在审批确认卡上)"`
	Background *bool  `json:"background,omitempty" desc:"默认 true：后台操作（不切前台、不动鼠标、不抢焦点）；false=前台（激活窗口+真实鼠标键盘）"`
	Steps      int    `json:"steps,omitempty" desc:"drag/mouse_move:插值步数(默认 8-12，越大越平滑)"`
	DurationMs int    `json:"duration_ms,omitempty" desc:"drag/mouse_move:移动耗时毫秒(默认 120-200)"`
	Role       string `json:"role,omitempty" desc:"UIA 元素定位：ControlType(如 Button/Edit/MenuItem/ListItem)；click/hover/mouse_down/mouse_up/drag 给了 role/name 时用元素中心替代 x/y"`
	Name       string `json:"name,omitempty" desc:"UIA 元素定位：元素名称(精确优先，其次子串)；elements/wait_for 用作过滤，click 等用作定位目标"`
	Condition  string `json:"condition,omitempty" desc:"wait_for:window=等窗口出现 / window_gone=等窗口消失 / element=等元素可用 / stable=等画面稳定（连续两帧一致=绘制完成）"`
	TimeoutMs  int    `json:"timeout_ms,omitempty" desc:"wait_for:超时毫秒(默认 5000，最大 30000)"`
	Lang       string `json:"lang,omitempty" desc:"ocr:识别语言(如 zh-Hans-CN；缺省用系统语言)"`
	Max        int    `json:"max,omitempty" desc:"elements:最多返回条数(默认 200)"`
}

/* NormalizeCuaApp 归一应用标识：小写、去空白。 */
func NormalizeCuaApp(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

/* CuaAppInList 判断应用是否在名单内（忽略大小写与 .exe 后缀差异）。 */
func CuaAppInList(app string, list []string) bool {
	want := strings.TrimSuffix(NormalizeCuaApp(app), ".exe")
	if want == "" {
		return false
	}
	for _, x := range list {
		if strings.TrimSuffix(NormalizeCuaApp(x), ".exe") == want {
			return true
		}
	}
	return false
}

/*
cuaUnsupported 是能力不可用时的统一工具结果：平台/模型不支持时让模型如实告知用户，

	而不抛错、不重试（与 media 的「当前无 xxx 能力」同构）。
*/
const cuaUnsupportedMsg = "当前不支持 compute use。请如实告知用户，不要重试或改用其他方式硬凑。"

/*
Computer 返回电脑操作工具（c 为 nil 时返回 nil）。

平台不支持时（如非 Windows）调用返回「当前不支持 compute use」。
权限/审批由 hooks.CuaGate 在调用前拦截处理；电脑操作是工具能力，不按模型开关。
*/
func Computer(c CuaIO) []types.Tool {
	if c == nil {
		return nil
	}
	computer := types.NewTool("computer",
		"操作用户桌面上的应用(截图/点击/输入/滚动/UIA 元素定位/OCR)。"+
			"action：list_windows=列可见窗口(app 进程名+标题+位置尺寸+是否前台/对话框);activate=切前台;"+
			"screenshot=截窗口(note 必填);screen=整屏截图(不用 app);click=点击(x/y 是截图图片像素坐标,左上角 0,0;count=2 双击);"+
			"drag=从 x,y 拖到 x2,y2;scroll=滚轮;hover=悬停;mouse_down/mouse_move/mouse_up=鼠标原子动作;"+
			"type=输入文本;key=组合键(enter/tab/ctrl+a…);clipboard_get/clipboard_set=读/写剪贴板(不用 app);"+
			"elements=列窗口 UIA 元素(可按 role/name 过滤);wait_for=条件等待(window/window_gone/element/stable);ocr=对最近截图做 OCR。"+
			"除 list_windows、screen、clipboard_get、clipboard_set 外都要 app(exe 名,如 notepad.exe)。"+
			"参数默认值、前后台(background)、权限与确认卡见 <tool-guide>;完整手册 load_skill computer-use。",
		func(ctx context.Context, in *computerArgs) (string, error) {
			if !c.Supported() {
				return cuaUnsupportedMsg + "（当前平台不支持，仅 Windows 实现了电脑操作）", nil
			}
			action := strings.TrimSpace(in.Action)
			if action == "" {
				return "", errors.New("action 必填（" + strings.Join(ComputerActions, "/") + "）")
			}
			if action == "list_windows" {
				return c.ListWindows()
			}
			app := NormalizeCuaApp(in.App)
			if app == "" && action != "clipboard_get" && action != "clipboard_set" && action != "screen" {
				return "", errors.New("app 必填（应用 exe 名，如 notepad.exe；可先 computer action=list_windows 查看）")
			}
			bg := in.Background == nil || *in.Background
			switch action {
			case "activate", "screenshot", "screen", "click", "drag", "scroll", "hover", "type", "key",
				"mouse_down", "mouse_move", "mouse_up", "clipboard_get", "clipboard_set",
				"elements", "wait_for", "ocr":
			default:
				return "", fmt.Errorf("未知 action %q（%s）", action, strings.Join(ComputerActions, "/"))
			}
			req := CuaRequest{
				Action: action, App: app, Window: in.Window,
				X: in.X, Y: in.Y, X2: in.X2, Y2: in.Y2,
				Button: in.Button, Count: in.Count, Text: in.Text, Keys: in.Keys, Amount: in.Amount,
				Note: in.Note, Background: bg, Steps: in.Steps, DurationMs: in.DurationMs,
				Role: strings.TrimSpace(in.Role), Name: strings.TrimSpace(in.Name),
				Condition: strings.TrimSpace(in.Condition), TimeoutMs: in.TimeoutMs,
				Lang: strings.TrimSpace(in.Lang), Max: in.Max,
			}
			return c.Do(req)
		})
	return []types.Tool{computer}
}

/* CuaGuide 是电脑操作的启用时机与关键纪律（详细手册在 computer-use 技能里）。 */
func CuaGuide() string {
	return "<tool-guide>\n" +
		"# 电脑操作 computer\n" +
		"- 什么时候用：任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个窗口的内容），且 terminal、browser、read_file 替代不了时；能用它们完成的事不要用 computer。\n" +
		"- 流程：先 list_windows 拿 exe 名 → screenshot 看清画面 → 小图标/按钮优先 elements 按 role/name 定位 → 动作后看回执，有疑问再截图；不靠估算像素盲点。\n" +
		"- 权限：按应用 exe 名白名单判定（名单内免确认、名单外弹确认卡）；screen / list_windows / 剪贴板恒免审；等待确认是正常流程，被拒后读理由停手或换方案。\n" +
		"- 平台不支持时返回「当前不支持 compute use」，如实告知用户。\n" +
		"- 坐标约定、前后台、回执与排错：load_skill computer-use。\n" +
		"</tool-guide>"
}
