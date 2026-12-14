/*
电脑操作（computer use）工具组：computer（截图/点击/输入/滚动……）与
request_compute_use（向用户申请开启本会话的电脑操作权限）。

权限模型（会话绑定）：
  - 会话总开关 ComputerUse（输入框右侧按钮 / 确认卡同意后打开）；
  - 应用白名单 = 全局安全配置的允许列表 ∪ 本会话已授权应用 CuaApps；
  - 总开关关、或目标应用不在白名单 → computer 被拦，工具结果提示模型
    调用 request_compute_use 申请（该调用被 cuaconfirm hook 拦下，弹确认卡，
    用户同意后由 grant 回调写入本会话权限并放行）。
list_windows 只读、无需权限（help 模型知道有哪些窗口与应用名）。
*/
package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
)

/*
	CuaIO 是电脑操作执行层的能力面（service.CuaService 实现）。

	app 是目标应用 exe 名（如 notepad.exe）；window 是可选的窗口标题子串。
	坐标一律以 screenshot 返回图片的像素为准。
*/
type CuaIO interface {
	Supported() bool
	ListWindows() (string, error)
	Activate(app, window string) (string, error)
	Screenshot(app, window, note string) (string, error)
	Click(app, window string, x, y int, button string, count int) (string, error)
	Drag(app, window string, x1, y1, x2, y2 int, button string) (string, error)
	Scroll(app, window string, x, y, amount int) (string, error)
	Type(app, window, text string) (string, error)
	Key(app, window, keys string) (string, error)
}

/*
	ComputerActions：computer 工具的全部 action，与 switch 分支同源维护；

安全策略表的键必须与之一一对应（TestToolRulesCoverActions 校验）。
*/
var ComputerActions = []string{"list_windows", "activate", "screenshot", "click", "drag", "scroll", "type", "key"}

type computerArgs struct {
	Action string `json:"action" desc:"list_windows=列出可见窗口(应用名/标题);activate=把窗口切到前台;screenshot=截图(返回图片);click=点击;drag=拖拽;scroll=滚轮;type=输入文本;key=按组合键"`
	App    string `json:"app,omitempty" desc:"目标应用 exe 名(如 notepad.exe;list_windows 可查);除 list_windows 外必填"`
	Window string `json:"window,omitempty" desc:"可选:窗口标题子串(同一应用多个窗口时挑目标)"`
	X      int    `json:"x,omitempty" desc:"screenshot 图片上的像素坐标(左上角 0,0):click/scroll 的位置;drag 起点 x"`
	Y      int    `json:"y,omitempty" desc:"同 x 的 y 坐标"`
	X2     int    `json:"x2,omitempty" desc:"drag:终点 x"`
	Y2     int    `json:"y2,omitempty" desc:"drag:终点 y"`
	Button string `json:"button,omitempty" desc:"click/drag:left(默认)/right/middle"`
	Count  int    `json:"count,omitempty" desc:"click:点击次数(默认 1;双击给 2)"`
	Text   string `json:"text,omitempty" desc:"type:要输入的文本(\\n 换行)"`
	Keys   string `json:"keys,omitempty" desc:"key:组合键,如 enter、tab、ctrl+a、ctrl+shift+s、alt+f4"`
	Amount int    `json:"amount,omitempty" desc:"scroll:滚动格数(正=向上,负=向下)"`
	Note   string `json:"note,omitempty" desc:"screenshot:这次看图要确认什么(必填)"`
}

type cuaRequestArgs struct {
	App     string   `json:"app" desc:"要操作的应用 exe 名(如 notepad.exe;可先用 computer action=list_windows 查)"`
	Purpose string   `json:"purpose" desc:"一句话说明为什么需要操作用户屏幕上这个应用(展示在确认卡上)"`
	Steps   []string `json:"steps,omitempty" desc:"打算在这个应用里做什么(1-8 条步骤,展示在确认卡上)"`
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

/* cuaGateBlocked 是 computer 被权限拦截时回给模型的结果（不是错误：让模型看到可执行的下一步）。 */
func cuaGateBlocked(reason string) string {
	return "⛔ 电脑操作被拦：" + reason +
		"。如确需操作用户桌面上的应用，请调用 request_compute_use（app=应用 exe 名，purpose=一句话说明为什么需要，steps=打算做什么）向用户申请；" +
		"用户同意后本会话即获得该应用权限，再重试本次 computer 调用。用户不同意或任务不依赖桌面操作时，请直接告诉用户并改用其他办法；不要绕过拦截反复重试。"
}

/* cuaUnsupported 是能力不可用时的统一工具结果：平台/模型不支持时让模型如实告知用户，
而不抛错、不重试（与 media 的「当前无 xxx 能力」同构）。 */
const cuaUnsupportedMsg = "当前不支持 compute use。请如实告知用户，不要重试或改用其他方式硬凑。"

/*
	Computer 返回电脑操作两工具（c 为 nil 或平台不支持时返回 nil）。

	prefs 实时读本会话偏好（ComputerUse / CuaApps）；allowed 读全局白名单；
	modelOK 判定当前主模型是否支持电脑操作（未勾选「支持电脑操作」的模型
	调用时返回「当前不支持 compute use」）；grant 在用户同意后把应用写入
	本会话（打开总开关 + 加白名单）并落盘，返回给模型的工具结果文案。
*/
func Computer(c CuaIO, prefs func() hooks.Prefs, allowed func() []string, modelOK func() bool, grant func(app string) (string, error)) []types.Tool {
	if c == nil {
		return nil
	}
	computer := types.NewTool("computer",
		"操作用户桌面上的应用（真实鼠标/键盘/截图，会话绑定权限）。"+
			"action：list_windows=列出可见窗口（app 进程名 + 标题，免权限）；activate=把窗口切到前台；"+
			"screenshot=把窗口截到前台并截图（返回 image_loading，模型直接看图；note 必填：这次看图要确认什么）；"+
			"click=点击（x/y 是截图图片上的像素坐标，左上角 0,0；button=left/right/middle；count 次）；"+
			"drag=从 (x,y) 拖到 (x2,y2)；scroll=在 (x,y) 滚轮（amount 格，正=向上）；"+
			"type=输入文本（Unicode 注入，\\n 换行）；key=组合键（enter/tab/esc/ctrl+a/ctrl+shift+s/alt+f4…）。"+
			"坐标一律以最近一次 screenshot 返回的图片像素为准（图片左上角=窗口左上角）；先截图看清楚再点，别按估算坐标盲点。"+
			"除 list_windows 外都要 app（exe 名，如 notepad.exe）。"+
			"权限：本会话未开启电脑操作、或 app 不在允许列表（全局白名单+本会话已授权）时调用会被拦并返回提示——按提示调用 request_compute_use 申请，用户在确认卡同意后再重试。",
		func(ctx context.Context, in *computerArgs) (string, error) {
			if !c.Supported() {
				return cuaUnsupportedMsg + "（当前平台不支持，仅 Windows 实现了电脑操作）", nil
			}
			if modelOK != nil && !modelOK() {
				return cuaUnsupportedMsg + "（当前主模型未启用电脑操作能力：到「设置 · 模型」编辑主模型勾选「支持电脑操作」，或切换到支持 computer use 的模型如 deepseek-flash 新版）", nil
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
			p := prefs()
			if !p.ComputerUse {
				return cuaGateBlocked("本会话尚未开启电脑操作权限（目标应用 " + app + "）"), nil
			}
			if !CuaAppInList(app, allowed()) && !CuaAppInList(app, p.CuaApps) {
				return cuaGateBlocked("应用 " + app + " 不在本会话允许列表（全局白名单与已授权应用里都没有它）"), nil
			}
			win := in.Window
			switch action {
			case "activate":
				return c.Activate(app, win)
			case "screenshot":
				return c.Screenshot(app, win, in.Note)
			case "click":
				return c.Click(app, win, in.X, in.Y, in.Button, in.Count)
			case "drag":
				return c.Drag(app, win, in.X, in.Y, in.X2, in.Y2, in.Button)
			case "scroll":
				return c.Scroll(app, win, in.X, in.Y, in.Amount)
			case "type":
				return c.Type(app, win, in.Text)
			case "key":
				return c.Key(app, win, in.Keys)
			}
			return "", fmt.Errorf("未知 action %q（list_windows/activate/screenshot/click/drag/scroll/type/key）", action)
		})

	request := types.NewTool(hooks.CuaRequestToolName,
		"向用户申请开启本会话的电脑操作权限（针对指定应用）。只在 computer 调用被拦截（返回 ⛔ 电脑操作被拦）后调用。"+
			"调用会弹出确认卡并阻塞本轮到用户回应：同意 → 打开本会话电脑操作开关并把 app 加入本会话允许列表，工具结果返回已开启，随后重试 computer；"+
			"拒绝 → 工具结果带回拒绝理由，不要重复提交，向用户说明或改用其他办法。"+
			"app 填目标应用 exe 名（如 notepad.exe，可先用 computer action=list_windows 查）；purpose 一句话说明为什么需要；steps 写打算做什么（1-8 条，展示给用户核对）。",
		func(ctx context.Context, in *cuaRequestArgs) (string, error) {
			if !c.Supported() {
				return cuaUnsupportedMsg + "（当前平台不支持，仅 Windows 实现了电脑操作）", nil
			}
			if modelOK != nil && !modelOK() {
				return cuaUnsupportedMsg + "（当前主模型未启用电脑操作能力：到「设置 · 模型」编辑主模型勾选「支持电脑操作」，或切换到支持 computer use 的模型如 deepseek-flash 新版）", nil
			}
			app := NormalizeCuaApp(in.App)
			if app == "" {
				return "", errors.New("app 必填（目标应用 exe 名，如 notepad.exe）")
			}
			if strings.TrimSpace(in.Purpose) == "" {
				return "", errors.New("purpose 必填：一句话说明为什么需要操作用户屏幕上的这个应用")
			}
			if len(in.Steps) > 8 {
				in.Steps = in.Steps[:8]
			}
			return grant(app)
		})
	return []types.Tool{computer, request}
}

/* CuaGuide 是电脑操作的启用时机与使用要点（system 附录）。 */
func CuaGuide() string {
	return "<tool-guide>\n" +
		"# 电脑操作 computer\n" +
		"- 什么时候用：任务必须在用户桌面上的某个应用里完成（操作 GUI、看某个应用窗口里的内容），且没有终端/浏览器/文件工具能替代时。能用 terminal、browser、文件工具完成的事不要用 computer。\n" +
		"- 先 `computer action=list_windows` 看窗口与应用名（exe 名），再决定目标 app。\n" +
		"- 权限是会话绑定的：本会话未开启、或目标应用不在允许列表（全局白名单 + 本会话已授权），computer 会被拦并返回 `⛔ 电脑操作被拦`。此时调用 `request_compute_use(app, purpose, steps)` 弹确认卡向用户申请；同意后重试 computer，拒绝就停下并告诉用户。不要重复申请，不要绕开。\n" +
		"- 看屏幕用 screenshot（note 写清这次要看什么），坐标以截图图片像素为准（左上角 0,0）；操作后不确定结果就再截一张确认。\n" +
		"- 坐标为截图坐标：窗口被移动/改变大小后旧坐标失效，要重新截图。\n" +
		"</tool-guide>"
}
