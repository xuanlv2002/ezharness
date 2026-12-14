/*
电脑操作（computer use）工具：computer（截图/点击/输入/滚动……）。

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
  - screenshot 会把同进程的弹出层（下拉菜单/弹出菜单/flyout）叠进截图。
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
CuaIO 是电脑操作执行层的能力面（service.CuaService 实现）。

app 是目标应用 exe 名（如 notepad.exe）；window 是可选的窗口标题子串。
坐标一律以 screenshot 返回图片的像素为准。background=true 走后台（不抢焦点），
false 走前台（SendInput）。
*/
type CuaIO interface {
	Supported() bool
	ListWindows() (string, error)
	Activate(app, window string) (string, error)
	Screenshot(app, window, note string, background bool) (string, error)
	Click(app, window string, x, y int, button string, count int, background bool) (string, error)
	Drag(app, window string, x1, y1, x2, y2 int, button string, background bool) (string, error)
	Scroll(app, window string, x, y, amount int, background bool) (string, error)
	Type(app, window, text string, background bool) (string, error)
	Key(app, window, keys string, background bool) (string, error)
}

/*
	ComputerActions：computer 工具的全部 action，与 switch 分支同源维护；

安全策略表的键必须与之一一对应（TestToolRulesCoverActions 校验）。
*/
var ComputerActions = []string{"list_windows", "activate", "screenshot", "click", "drag", "scroll", "type", "key"}

type computerArgs struct {
	Action     string `json:"action" desc:"list_windows=列出可见窗口(应用名/标题);activate=把窗口切到前台;screenshot=截图(返回图片);click=点击;drag=拖拽;scroll=滚轮;type=输入文本;key=按组合键"`
	App        string `json:"app,omitempty" desc:"目标应用 exe 名(如 notepad.exe;list_windows 可查);除 list_windows 外必填"`
	Window     string `json:"window,omitempty" desc:"可选:窗口标题子串(同一应用多个窗口时挑目标)"`
	X          int    `json:"x,omitempty" desc:"screenshot 图片上的像素坐标(左上角 0,0):click/scroll 的位置;drag 起点 x"`
	Y          int    `json:"y,omitempty" desc:"同 x 的 y 坐标"`
	X2         int    `json:"x2,omitempty" desc:"drag:终点 x"`
	Y2         int    `json:"y2,omitempty" desc:"drag:终点 y"`
	Button     string `json:"button,omitempty" desc:"click/drag:left(默认)/right/middle"`
	Count      int    `json:"count,omitempty" desc:"click:点击次数(默认 1;双击给 2)"`
	Text       string `json:"text,omitempty" desc:"type:要输入的文本(\\n 换行)"`
	Keys       string `json:"keys,omitempty" desc:"key:组合键,如 enter、tab、ctrl+a、ctrl+shift+s、alt+f4"`
	Amount     int    `json:"amount,omitempty" desc:"scroll:滚动格数(正=向上,负=向下)"`
	Note       string `json:"note,omitempty" desc:"screenshot:这次看图要确认什么(必填)"`
	Reason     string `json:"reason,omitempty" desc:"可选:一句话说明这步操作的目的(展示在审批确认卡上)"`
	Background *bool  `json:"background,omitempty" desc:"默认 true：后台操作（不切前台、不动鼠标、不抢焦点）；false=前台（激活窗口+真实鼠标键盘，后台无效时用）"`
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
		"操作用户桌面上的应用（截图/点击/输入/滚动）。"+
			"action：list_windows=列出可见窗口（app 进程名 + 标题 + 位置尺寸 + 是否前台，恒免确认）；activate=把窗口切到前台；"+
			"screenshot=截窗口（返回 image_loading，模型直接看图；note 必填：这次看图要确认什么）；"+
			"click=点击（x/y 是截图图片上的像素坐标，左上角 0,0；button=left/right/middle；count 次）；"+
			"drag=从 (x,y) 拖到 (x2,y2)；scroll=在 (x,y) 滚轮（amount 格，正=向上）；"+
			"type=输入文本（\\n 换行）；key=组合键（enter/tab/esc/ctrl+a/ctrl+shift+s/alt+f4…）。"+
			"坐标一律以最近一次 screenshot 返回的图片像素为准（图片左上角=窗口左上角）；先截图看清楚再点，别按估算坐标盲点。"+
			"除 list_windows 外都要 app（exe 名，如 notepad.exe）。reason 可选：一句话说明这步操作的目的（展示在审批确认卡上）。"+
			"background 默认 true=后台操作（不切前台/不动鼠标）：screenshot 离屏渲染、其余动作发窗口消息；"+
			"对 Chromium/Electron 等自绘应用可能无效——操作后截图没变化就改 background=false（切前台 + 真实鼠标键盘）重试；"+
			"带修饰键的组合键（ctrl+a 等）后台无效，会自动切前台执行；screenshot 会合成同进程弹出层（下拉菜单/弹出菜单），点开的下拉在截图里看得到。"+
			"权限：安全页「电脑操作 · 允许访问」按应用 exe 名的名单 + 四档（白名单=名单内免确认、黑名单=名单内每次确认、每次询问=全部确认、免审=全部免确认），不区分 action；本会话同意过的应用记入已授权列表免卡——需确认时会弹确认卡并阻塞，用户可选「仅本会话」「加入白名单并同意」或「拒绝」；被拒时理由会作为工具结果返回。",
		func(ctx context.Context, in *computerArgs) (string, error) {
			if !c.Supported() {
				return cuaUnsupportedMsg + "（当前平台不支持，仅 Windows 实现了电脑操作）", nil
			}
			action := strings.TrimSpace(in.Action)
			if action == "" {
				return "", errors.New("action 必填（list_windows/activate/screenshot/click/drag/scroll/type/key）")
			}
			if action == "list_windows" {
				return c.ListWindows()
			}
			app := NormalizeCuaApp(in.App)
			if app == "" {
				return "", errors.New("app 必填（应用 exe 名，如 notepad.exe；可先 computer action=list_windows 查看）")
			}
			bg := in.Background == nil || *in.Background
			win := in.Window
			switch action {
			case "activate":
				return c.Activate(app, win)
			case "screenshot":
				return c.Screenshot(app, win, in.Note, bg)
			case "click":
				return c.Click(app, win, in.X, in.Y, in.Button, in.Count, bg)
			case "drag":
				return c.Drag(app, win, in.X, in.Y, in.X2, in.Y2, in.Button, bg)
			case "scroll":
				return c.Scroll(app, win, in.X, in.Y, in.Amount, bg)
			case "type":
				return c.Type(app, win, in.Text, bg)
			case "key":
				return c.Key(app, win, in.Keys, bg)
			}
			return "", fmt.Errorf("未知 action %q（list_windows/activate/screenshot/click/drag/scroll/type/key）", action)
		})
	return []types.Tool{computer}
}

/* CuaGuide 是电脑操作的启用时机与使用要点（system 附录）。 */
func CuaGuide() string {
	return "<tool-guide>\n" +
		"# 电脑操作 computer\n" +
		"- 什么时候用：任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个应用窗口里的内容），且没有终端/浏览器/文件工具能替代时。能用 terminal、browser、read_file 完成的事不要用 computer。\n" +
		"- 先 `computer action=list_windows` 看窗口与应用名（exe 名；同名多窗用 window 标题子串挑目标），再决定 app。\n" +
		"- 标准流程：screenshot（看清当前画面、确定坐标）→ 动作（click/type/key/scroll…）→ 再 screenshot 确认结果（「操作后截图」是验证，不是多余）。\n" +
		"- 坐标以 screenshot 图片像素为准（左上角 0,0）；窗口被移动/改大小/切前台后旧坐标失效，要重新截图。screenshot 的 note 写清这次要看什么。\n" +
		"- 后台优先：background 默认 true，不切前台、不动鼠标、不抢用户焦点——screenshot 离屏渲染，其余动作发窗口消息。对自绘输入的应用（Chromium/Electron 类）后台可能不生效：操作后 screenshot 没变化，就改 background=false 用前台模式（激活窗口 + 真实鼠标键盘）重试一次，不要反复盲试。activate 动作本身就是切前台。\n" +
		"- 带修饰键的组合键（ctrl+a、alt+f4 等）后台 PostMessage 带不了修饰键，工具会自动切前台执行，不用手动传 background=false。\n" +
		"- 下拉菜单/弹出菜单/菜单栏下拉属于独立弹出窗口，screenshot 已自动把同进程弹出层叠到窗口截图上，点开后直接 screenshot 就能看到菜单项；若仍看不到，先 list_windows 确认是否出现了新窗口。\n" +
		"- 权限：安全页「电脑操作 · 允许访问」（按应用 exe 名匹配，不区分 action；白名单=名单内免确认、黑名单=名单内每次确认、每次询问=全部确认、免审=全部免确认）。需确认时会弹确认卡并阻塞等待用户——等待是正常流程，不要为躲避确认改用其他工具变相完成同一操作。用户同意后该应用记入本会话已授权列表，同应用下次免卡；被拒绝时理由作为工具结果返回，读理由后停手或换方案，不要原样重试、不要绕过拦截。\n" +
		"- 每次动作带 reason（一句话说明这一步的目的）；一次只做一步，确认结果后再做下一步，不要连发多个盲操作。\n" +
		"- 平台不支持时调用返回「当前不支持 compute use」，如实告知用户即可。\n" +
		"</tool-guide>"
}
