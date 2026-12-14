/*
电脑操作（computer use）工具：computer（截图/点击/输入/滚动/UIA 元素定位……）。

权限不在这里判：调用先过 hooks.CuaGate（装配层按安全页 computer 规则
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
		"操作用户桌面上的应用（截图/点击/输入/滚动/UIA 元素定位/OCR）。"+
			"action：list_windows=列出可见窗口（app 进程名 + 标题 + 位置尺寸 + 是否前台/是否对话框，恒免确认）；activate=把窗口切到前台；"+
			"screenshot=截窗口（返回 image_loading，模型直接看图；note 必填：这次看图要确认什么）；screen=截整个桌面（多窗口/多层对话框并存时用，返回 image_loading；不用 app）；"+
			"click=点击（x/y 是截图图片上的像素坐标，左上角 0,0；button=left/right/middle；count 次）；"+
			"drag=从 (x,y) 拖到 (x2,y2)（steps/duration_ms 控制平滑度）；scroll=在 (x,y) 滚轮（amount 格，正=向上）；hover=悬停；"+
			"mouse_down/mouse_move/mouse_up=鼠标原子动作（按住—移动—松开，用于画图类拖拽画形状）；"+
			"type=输入文本（\\n 换行）；key=组合键（enter/tab/esc/ctrl+a/ctrl+shift+s/alt+f4…）；"+
			"clipboard_get/clipboard_set=读/写系统剪贴板（长文本先 clipboard_set 再 key ctrl+v 粘贴）；"+
			"elements=列出窗口 UIA 可访问元素（role/name/aid/x/y/w/h/enabled，坐标同为截图坐标；可按 role/name 过滤）；"+
			"wait_for=条件等待（condition=window 窗口出现 / window_gone 消失 / element 元素可用 / stable 画面稳定，timeout_ms 默认 5000）；"+
			"ocr=对最近截图做 OCR 输出文字（可选 lang，如 zh-Hans-CN）。"+
			"坐标一律以最近一次 screenshot 返回的图片像素为准（图片左上角=窗口左上角）；先截图看清楚再点，别按估算坐标盲点；小图标/按钮优先用 elements 查 role/name 再用 role/name 定位点击，别猜像素。"+
			"除 list_windows、screen、clipboard_get、clipboard_set 外都要 app（exe 名，如 notepad.exe）。reason 可选：一句话说明这步操作的目的（展示在审批确认卡上）。"+
			"background 默认 true=后台操作（不切前台/不动鼠标）：screenshot 离屏渲染、其余动作发窗口消息；"+
			"对 Chromium/Electron/WinUI/MFC 等自绘应用后台可能无效：工具按窗口类预判（这些类直接前台执行并注明），其他应用则靠动作回执（命中目标 + 前后像素差异）自动判定——后台无变化时自动切前台重试一次，并在同一进程内记住该应用后续直接前台执行；"+
			"带修饰键的组合键（ctrl+a 等）后台无效，会自动切前台执行；screenshot 会合成同进程弹出层（下拉菜单/弹出菜单），同进程模态对话框（另存为等）自动指向对话框。"+
			"权限：安全页「电脑操作 · 允许访问」按应用 exe 名的名单 + 四档（白名单=名单内免确认、黑名单=名单内每次确认、每次询问=全部确认、免审=全部免确认），不区分 action；本会话同意过的应用记入已授权列表免卡——需确认时会弹确认卡并阻塞，用户可选「仅本会话」「加入白名单并同意」或「拒绝」；被拒时理由会作为工具结果返回。",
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

/* CuaGuide 是电脑操作的启用时机与使用要点（system 附录）。 */
func CuaGuide() string {
	return "<tool-guide>\n" +
		"# 电脑操作 computer\n" +
		"- 什么时候用：任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个应用窗口里的内容），且没有终端/浏览器/文件工具能替代时。能用 terminal、browser、read_file 完成的事不要用 computer。\n" +
		"- 先 `computer action=list_windows` 看窗口与应用名（exe 名；同名多窗用 window 标题子串挑目标），再决定 app。带 dialog=true 的是同进程对话框（另存为等），app 指向它所属进程即可，工具会自动优先对话框窗口。多个窗口/多层对话框同时可见时用 `screen` 整屏截图看清全貌。\n" +
		"- 标准流程：screenshot（看清当前画面、确定坐标）→ 动作（click/type/key/scroll…）→ 看动作回执（命中目标 + 前后像素差异）→ 有疑问再 screenshot 确认。\n" +
		"- 小图标/按钮/菜单项优先用 `elements` 查 UIA 元素（role/name/bounds），再用 `role`/`name` 定位点击（如 action=click, role=Button, name=保存），不要凭截图猜像素坐标；像素坐标只在不支持 UIA 的自绘界面用。\n" +
		"- 坐标以 screenshot 图片像素为准（左上角 0,0）；窗口被移动/改大小/切前台后旧坐标失效，要重新截图。screenshot 的 note 写清这次要看什么。\n" +
		"- 后台优先：background 默认 true，不切前台、不动鼠标、不抢用户焦点。自绘类应用（Chromium/Electron/WinUI/MFC——窗口类为 Chrome_WidgetWin/Afx:/MSPaintApp 等）工具会直接前台执行并注明；其他应用若后台无变化会自动切前台重试一次并记住该应用。若回执显示「前台重试后仍无变化」，再截图确认，不要反复盲试同一动作。activate 动作本身就是切前台。\n" +
		"- 画图/框选这类按住拖动：用 mouse_down → 多次 mouse_move（steps/duration_ms 控制平滑度）→ mouse_up，或直接用 drag（带 steps/duration_ms）。\n" +
		"- 长文本输入：先 clipboard_set 写入剪贴板，再 key ctrl+v 粘贴，比逐字 type 快且稳。\n" +
		"- 等窗口弹出/等按钮可用/等绘制完成：用 wait_for（condition=window / window_gone / element / stable，timeout_ms），不要用 sleep 硬等。\n" +
		"- 细字号菜单或看不清的截图文字：用 ocr（对最近一次截图做文字识别）辅助核对。\n" +
		"- 带修饰键的组合键（ctrl+a、alt+f4 等）后台 PostMessage 带不了修饰键，工具会自动切前台执行，不用手动传 background=false。\n" +
		"- 下拉菜单/弹出菜单/菜单栏下拉属于独立弹出窗口，screenshot 已自动把同进程弹出层叠到窗口截图上，点开后直接 screenshot 就能看到菜单项；若仍看不到，先 list_windows 确认是否出现了新窗口。\n" +
		"- 权限：安全页「电脑操作 · 允许访问」（按应用 exe 名匹配，不区分 action；白名单=名单内免确认、黑名单=名单内每次确认、每次询问=全部确认、免审=全部免确认）。需确认时会弹确认卡并阻塞等待用户——等待是正常流程，不要为躲避确认改用其他工具变相完成同一操作。用户同意后该应用记入本会话已授权列表，同应用下次免卡；被拒绝时理由作为工具结果返回，读理由后停手或换方案，不要原样重试、不要绕过拦截。\n" +
		"- 每次动作带 reason（一句话说明这一步的目的）；一次只做一步，确认结果后再做下一步，不要连发多个盲操作。\n" +
		"- 平台不支持时调用返回「当前不支持 compute use」，如实告知用户即可。\n" +
		"</tool-guide>"
}
