/*
电脑操作（computer use）工具：computer（接管态 + 观察 + 操作）。

接管态：AI 控制用户桌面期间需要显式进入，用户知情。
  - computer action=active：请求接管电脑（hooks.CuaGate 弹「接管电脑」确认卡等用户同意）；
    同意后本轮进入接管态，屏幕显示「AI 正在控制电脑 · 按 Esc 退出接管」。
  - computer action=cancel：模型自己结束接管（操作完成后调用）。
  - 用户按 Esc：退出接管（等同 action=cancel，本轮继续不取消）；本轮结束（正常/取消/出错）也自动退出接管。
  - 未接管时调用其他 action 返回「尚未接管电脑」。
  - 观察类动作（list_windows/screenshot/elements/wait_for/ocr/clipboard_get）在接管态内免确认；
    操作类动作（click/drag/scroll/type/key/clipboard_set）真实鼠标键盘（先激活目标窗口，SendInput），
    带动作回执（命中窗口 + 动作前后像素差异，before/after PNG 落盘）。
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
坐标一律以 screenshot 返回图片的像素为准。
*/
type CuaIO interface {
	Supported() bool
	ListWindows() (string, error)
	Do(req CuaRequest) (string, error)
}

/* ComputerActions：computer 工具的全部 action（active/cancel + 观察 + 操作）。 */
var ComputerActions = []string{
	"active", "cancel",
	"list_windows", "screenshot", "elements", "wait_for", "ocr", "clipboard_get",
	"click", "drag", "scroll", "type", "key", "clipboard_set",
}

type computerArgs struct {
	Action     string `json:"action" desc:"动作：接管 active=请求接管电脑（弹确认卡，同意后本轮可操作）/ cancel=结束接管；观察 list_windows=列窗口 / screenshot=截图（给 app 截窗口，不给截整屏）/ elements=列 UIA 元素 / wait_for 条件等待 / ocr 识别文字 / clipboard_get 读剪贴板；操作 click 点击 / drag 拖拽 / scroll 滚轮 / type 输入 / key 按键 / clipboard_set 写剪贴板。未接管时其他 action 返回未接管"`
	App        string `json:"app,omitempty" desc:"目标应用 exe 名(如 notepad.exe;list_windows 可查；UWP 的 hosted 字段里的真实应用 exe 也可用)；除 active、cancel、list_windows、screenshot(整屏)、clipboard_get、clipboard_set 以及带 window 标题的 wait_for 外必填"`
	Window     string `json:"window,omitempty" desc:"可选:窗口标题子串(同一应用多个窗口时挑目标;同进程有模态对话框时自动指向对话框)"`
	X          int    `json:"x,omitempty" desc:"screenshot 图片上的像素坐标(左上角 0,0):click/scroll 的位置;drag 起点 x"`
	Y          int    `json:"y,omitempty" desc:"同 x 的 y 坐标"`
	X2         int    `json:"x2,omitempty" desc:"drag:终点 x"`
	Y2         int    `json:"y2,omitempty" desc:"drag:终点 y"`
	Button     string `json:"button,omitempty" desc:"click/drag:left(默认)/right/middle"`
	Count      int    `json:"count,omitempty" desc:"click:点击次数(默认 1;双击给 2)"`
	Text       string `json:"text,omitempty" desc:"type:要输入的文本(\\n 换行);clipboard_set:要写入剪贴板的文本"`
	Keys       string `json:"keys,omitempty" desc:"key:组合键,如 enter、tab、ctrl+a、ctrl+shift+s、alt+f4"`
	Amount     int    `json:"amount,omitempty" desc:"scroll:滚动格数(正=向上,负=向下)"`
	Note       string `json:"note,omitempty" desc:"screenshot:这次看图要确认什么"`
	Reason     string `json:"reason,omitempty" desc:"可选:一句话说明接管/这一步操作的目的(展示在接管确认卡上)"`
	Steps      int    `json:"steps,omitempty" desc:"drag:移动插值步数(默认 12)"`
	DurationMs int    `json:"duration_ms,omitempty" desc:"drag:移动耗时毫秒(默认 150)"`
	Role       string `json:"role,omitempty" desc:"UIA 元素定位：ControlType(如 Button/Edit/MenuItem/ListItem)；click 给了 role/name 时用元素中心替代 x/y"`
	Name       string `json:"name,omitempty" desc:"UIA 元素定位：元素名称(精确优先，其次子串)；elements/wait_for 用作过滤，click 用作定位目标"`
	Condition  string `json:"condition,omitempty" desc:"wait_for:window=等窗口出现 / window_gone=等窗口消失 / element=等元素可用 / stable=等画面稳定（连续两帧一致=绘制完成）；window/window_gone 给了 window 标题时 app 可省，app 名做前缀宽松匹配（calc 可匹到 calculatorapp.exe）"`
	TimeoutMs  int    `json:"timeout_ms,omitempty" desc:"wait_for:超时毫秒(默认 5000，最大 30000)"`
	Lang       string `json:"lang,omitempty" desc:"ocr:识别语言(如 zh-Hans-CN；缺省用系统语言)"`
	Max        int    `json:"max,omitempty" desc:"elements:最多返回条数(默认 200)"`
}

/* NormalizeCuaApp 归一应用标识：小写、去空白。 */
func NormalizeCuaApp(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

/*
cuaUnsupportedMsg 是能力不可用时的统一工具结果：平台/模型不支持时让模型如实告知用户，

	而不抛错、不重试（与 media 的「当前无 xxx 能力」同构）。
*/
const cuaUnsupportedMsg = "当前不支持 compute use。请如实告知用户，不要重试或改用其他方式硬凑。"

/*
Computer 返回电脑操作工具（c 为 nil 时返回 nil）。

平台不支持时（如非 Windows）调用返回「当前不支持 compute use」。
接管确认与接管态判定由 hooks.CuaGate 在调用前拦截处理；电脑操作是工具能力，不按模型开关。
*/
func Computer(c CuaIO) []types.Tool {
	if c == nil {
		return nil
	}
	computer := types.NewTool("computer",
		"操作用户桌面上的应用(截图/点击/输入/滚动/UIA 元素定位/OCR)。"+
			"必须先进接管：action=active 请求接管电脑（必弹确认卡等用户同意），接管态内只读动作直接执行，"+
			"有副作用的动作按应用判定——白名单内免确认、名单外弹应用授权卡；操作完成后 action=cancel 结束接管；用户按 Esc 会退出接管（本轮继续，后续动作需重新 active）。"+
			"观察类 action：list_windows=列可见窗口(app 进程名+标题+位置尺寸；UWP 窗口另带 hosted=真实应用 exe);screenshot=截图(app 给则截窗口,不给截整屏;note 写看图目的);"+
			"elements=列窗口 UIA 元素(可按 role/name 过滤);wait_for=条件等待(window/window_gone/element/stable);ocr=识别截图文字;clipboard_get=读剪贴板。"+
			"操作类 action（真实鼠标键盘，先激活目标窗口）：click=点击(x/y 是截图坐标,左上角 0,0;count=2 双击;也可 role/name 定位元素);"+
			"drag=从 x,y 拖到 x2,y2;scroll=滚轮;type=输入文本;key=组合键(enter/tab/ctrl+a…);clipboard_set=写剪贴板。"+
			"除 active、cancel、list_windows、screenshot(整屏)、clipboard_get、clipboard_set 外都要 app(exe 名,如 notepad.exe；wait_for 给了 window 标题时可省)。"+
			"完整手册 load_skill computer-use。",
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
			switch action {
			case "active":
				return "已接管电脑：本轮内 computer 动作无需再次确认，直接执行。屏幕上有接管提示，用户按 Esc 会退出接管（本轮继续，后续动作需重新 active）；操作完成后请调用 computer action=cancel 结束接管。", nil
			case "cancel":
				return "已结束电脑接管。", nil
			case "screenshot", "elements", "wait_for", "ocr",
				"click", "drag", "scroll", "type", "key", "clipboard_get", "clipboard_set":
			default:
				return "", fmt.Errorf("未知 action %q（%s）", action, strings.Join(ComputerActions, "/"))
			}
			app := NormalizeCuaApp(in.App)
			appOptional := action == "screenshot" || action == "clipboard_get" || action == "clipboard_set" ||
				(action == "wait_for" && strings.TrimSpace(in.Window) != "" && (strings.TrimSpace(in.Condition) == "" || in.Condition == "window" || in.Condition == "window_gone"))
			if app == "" && !appOptional {
				return "", errors.New("app 必填（应用 exe 名，如 notepad.exe；可先 computer action=list_windows 查看）")
			}
			req := CuaRequest{
				Action: action, App: app, Window: in.Window,
				X: in.X, Y: in.Y, X2: in.X2, Y2: in.Y2,
				Button: in.Button, Count: in.Count, Text: in.Text, Keys: in.Keys, Amount: in.Amount,
				Note: in.Note, Steps: in.Steps, DurationMs: in.DurationMs,
				Role: strings.TrimSpace(in.Role), Name: strings.TrimSpace(in.Name),
				Condition: strings.TrimSpace(in.Condition), TimeoutMs: in.TimeoutMs,
				Lang: strings.TrimSpace(in.Lang), Max: in.Max,
			}
			return c.Do(req)
		})
	return []types.Tool{computer}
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

/* CuaGuide 是电脑操作的启用时机与关键纪律（详细手册在 computer-use 技能里）。 */
func CuaGuide() string {
	return "<tool-guide>\n" +
		"# 电脑操作 computer\n" +
		"- 什么时候用：任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个窗口的内容），且 terminal、browser、read_file 替代不了时；能用它们完成的事不要用 computer。\n" +
		"- 接管态：先 computer action=active 弹「接管电脑」确认卡（必弹），用户同意后本轮进入接管态、屏幕显示接管提示；只读动作直接执行，有副作用的动作按应用判定：安全页「电脑操作」白名单内免确认、名单外弹应用授权卡（可仅本会话 / 加入白名单 / 拒绝）；操作完成请 action=cancel 结束接管；用户按 Esc 退出接管（等同 cancel，本轮继续）。未接管时其他 action 返回「尚未接管电脑」；被拒绝时读理由停手或换方案。\n" +
		"- 流程：active → list_windows 拿 exe 名 → screenshot 看清画面 → 小图标/按钮优先 elements 按 role/name 定位 → 动作后看回执（有变化时动作后画面已随回执直接进上下文，不必再 screenshot/read_file 取图），无变化或要换区域再看截图 → cancel；不靠估算像素盲点。输入前会自动激活目标窗口（真实鼠标键盘）。\n" +
		"- 回执判定：画面变化极小（<0.05%）多半只变了标题栏/悬停高亮，操作未必生效——对照动作后画面确认，必要时重点或改用 keyboard/type；画面无变化时同样只看画面确认是否真的没反应。\n" +
		"- 平台不支持时返回「当前不支持 compute use」，如实告知用户。\n" +
		"- 启动应用：terminal 里 start <exe> 只认 PATH 里的程序；UWP 真实 exe 名（calculatorapp.exe 等）不在 PATH，start 它会弹「找不到文件」对话框把命令卡到超时——用 start calc / start ms-settings: / start notepad.exe 这类。\n" +
		"- 坐标约定、回执与排错：load_skill computer-use。\n" +
		"</tool-guide>"
}
