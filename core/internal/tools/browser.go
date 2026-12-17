/*
共享浏览器工具组(browser_tab / browser_action):AI 与用户操控魔法看板里
的同一批真实 Chromium 标签,全局共享(个人助手语义)。页面镜像到工作区
抽屉·浏览器页供用户实时共见;用户接管在抽屉页原生完成。检索、查资料、
操作网页用本组工具(与 terminal 互补:那是本机命令,这是真实浏览器);
截图经 image_loading 请求标记转持久化图片消息(多模态模型直接看图)。

按 AI 心智分两面:tab 管标签生命周期;action 操作/观察单个标签页——
操作(navigate/click/type/key/scroll)、观察(screenshot/read)、
devtools(eval/console/network)。依赖倒置:tools 只依赖 BrowserIO 接口,
由 service.BrowserService 实现(service 已 import tools,反向引用会循环)。
*/
package tools

import (
	"context"
	"fmt"

	"github.com/xuanlv2002/ezloop/types"
)

/*
	BrowserIO 是共享浏览器服务的能力面(service.BrowserService 实现)。

ctx 透传本轮上下文:用户停止时打断在途的桥调用等待。
操作返回统一为标签状态 JSON:id/name/desc/origin/url/title/loading/note(read 正文放 output)。
*/
type BrowserIO interface {
	/* StartBrowser 新建标签(name 必填,desc 可选)并可选导航 */
	StartBrowser(ctx context.Context, name, desc, url string, timeoutMs int) (string, error)
	/* NavigateBrowser 跳转并等加载 */
	NavigateBrowser(ctx context.Context, tabID, url string, timeoutMs int) (string, error)
	/* UploadBrowser 给 <input type=file> 设置文件(files=本机绝对路径,逗号分隔) */
	UploadBrowser(ctx context.Context, tabID, selector, files string) (string, error)
	/* ReadBrowser 读页面(modes 见工具说明;selector 供 html/element 定位) */
	ReadBrowser(ctx context.Context, tabID, mode, selector string, chars, timeoutMs int) (string, error)
	/* ScreenshotBrowser 截图(默认视口,fullPage=true 截整页;落盘+image_loading 请求标记;note=看图目的;timeoutMs=等首帧上限) */
	ScreenshotBrowser(ctx context.Context, tabID string, fullPage bool, selector string, zoom int, note string, timeoutMs int) (string, error)
	/* FilmstripBrowser 连续多帧截图（seconds 秒内 frames 帧，看加载/动画/过渡过程） */
	FilmstripBrowser(ctx context.Context, tabID string, seconds, frames int, note string, timeoutMs int) (string, error)
	/* EvalBrowser 页面内执行 JS(改 DOM / 读状态;返回求值结果) */
	EvalBrowser(ctx context.Context, tabID, js string) (string, error)
	/* ConsoleBrowser 读/清控制台(errorsOnly 只留 error;mode=read|clear) */
	ConsoleBrowser(ctx context.Context, tabID, mode string, errorsOnly bool) (string, error)
	/* NetworkBrowser 读网络请求:index=0 返回清单,>0 返回该序号的详情(headers+响应体) */
	NetworkBrowser(ctx context.Context, tabID string, index int, filter string, errorsOnly bool) (string, error)
	/* CloseBrowserTab 关闭标签,返回 {"id":..,"closed":true} */
	CloseBrowserTab(ctx context.Context, tabID string) (string, error)
	/* ListBrowserTabsJSON 标签清单(JSON 数组,条目含 id/name/desc/origin/url/title/loading/active) */
	ListBrowserTabsJSON(ctx context.Context) string
	/* SelectTab 把某个标签切到前台(用户也会看到它) */
	SelectTab(ctx context.Context, tabID string) (string, error)
	/* ModelSeesImages 主模型是否多模态(截图返回形态裁决) */
	ModelSeesImages() bool
}

/*
	BrowserTabActions / BrowserActionActions：全部 action，与 switch 分支同源维护；

安全策略表的键必须与之一一对应（TestToolRulesCoverActions 校验）。
*/
var BrowserTabActions = []string{"open", "list", "select", "close"}
var BrowserActionActions = []string{"navigate", "read", "eval", "console", "network", "screenshot", "filmstrip", "upload"}

type browserTabArgs struct {
	Action    string `json:"action" desc:"open=新建标签(可带首跳网址);list=列出全部标签;select=切到前台(用户也会看到);close=关闭标签"`
	Name      string `json:"name,omitempty" desc:"open:标签名,会显示在看板的标签条上——起个用户一眼能认出来的(如 查竞品、看文档),别用 b1/test 这种"`
	Desc      string `json:"desc,omitempty" desc:"open:标签描述,详细说明用途(可选)"`
	URL       string `json:"url,omitempty" desc:"open:创建后立即打开的网址(可选)"`
	TimeoutMs int    `json:"timeoutMs,omitempty" desc:"open:导航等待上限毫秒,默认 20000;首次使用会自动下载 Chromium,此时给 600000"`
	TabID     string `json:"tabId,omitempty" desc:"select/close:目标标签 id"`
}

type browserActionArgs struct {
	Action     string `json:"action" desc:"navigate=打开网址;read=读页面;eval=页面内执行JS;console=读/清控制台;network=读网络请求;screenshot=截图;upload=上传文件"`
	TabID      string `json:"tabId" desc:"目标标签 id(browser_tab 的 list 可查)"`
	URL        string `json:"url,omitempty" desc:"navigate:要打开的网址"`
	TimeoutMs  int    `json:"timeoutMs,omitempty" desc:"navigate/screenshot/read:等待上限毫秒(navigate 默认 20000,截图 10000,读取 8000;慢页可调大)"`
	Selector   string `json:"selector,omitempty" desc:"CSS 选择器(upload/screenshot/read;read 的 text/html/element 用它只读该元素,选择器穿透 shadow DOM 与同源 iframe)"`
	FullPage   bool   `json:"fullPage,omitempty" desc:"screenshot:截整页(默认只截当前视口;整页按视口高分段,段数超上限只截前几段并带说明)"`
	Zoom       int    `json:"zoom,omitempty" desc:"screenshot 配 selector:输出放大倍数(1-4)。不给则自动——小元素会放大到看得清;核对样式细节时用"`
	Mode       string `json:"mode,omitempty" desc:"read:text=正文(默认);html=DOM;elements=可交互元素清单(含选择器);links=链接;element=单元素详情;frames=子帧清单。console:read(默认)/clear"`
	Index      int    `json:"index,omitempty" desc:"network:清单里的序号 #n,给了就返回该条详情(请求/响应头 + 响应体)"`
	ErrorsOnly bool   `json:"errorsOnly,omitempty" desc:"console:只看 error;network:只看失败/4xx/5xx"`
	Filter     string `json:"filter,omitempty" desc:"network:URL 子串过滤"`
	Chars      int    `json:"chars,omitempty" desc:"read:text/html/elements/links:返回字符数上限(从头保留),默认 4000,上限 20000"`
	Note       string `json:"note,omitempty" desc:"screenshot:本次看图要确认什么(验证哪个假设/看哪个区域);目的会随图片一起写入上下文"`
	Seconds    int    `json:"seconds,omitempty" desc:"filmstrip:连续截图的总时长秒数(默认 3，1-10)"`
	Frames     int    `json:"frames,omitempty" desc:"filmstrip:截多少帧(默认 4，2-6；帧数硬上限 6，避免一次进太多图)"`
	JS         string `json:"js,omitempty" desc:"eval:在页面内执行的 JS(自动按 async 函数包裹:顶层可直接 await,末尾表达式自动作为返回值(同浏览器 console),也可显式 return;真实异常含堆栈会回传。已注入 __ezOne/__ezAll 深查询辅助)"`
	Files      string `json:"files,omitempty" desc:"upload:本机文件绝对路径,多个用逗号分隔"`
}

/* SharedBrowser 构造浏览器两工具(b 为 nil 返回 nil,测试装配可不注入)。 */
func SharedBrowser(b BrowserIO) []types.Tool {
	if b == nil {
		return nil
	}
	return []types.Tool{
		types.NewTool("browser_tab",
			"浏览器标签管理(真实 Chromium,画面镜像到工作区抽屉,用户实时共见可接管)。"+
				"open=新建标签并可选导航(name 简短名称,desc 详细描述,url 可选,timeoutMs 导航等待上限);"+
				"list=列出全部标签(所有会话共享,含用户手开的);select=切到前台;close=关闭标签。"+
				"返回 JSON:id/name/desc/origin/url/title/loading/label/note(close 为 {id,closed});label 是标签条上用户看到的那行「网页标题 · 标签名」。"+
				"冷启动/等待上限等注意点见 <tool-guide>,细节 load_skill browser。",
			func(ctx context.Context, in *browserTabArgs) (string, error) {
				switch in.Action {
				case "open":
					return b.StartBrowser(ctx, in.Name, in.Desc, in.URL, in.TimeoutMs)
				case "list":
					return b.ListBrowserTabsJSON(ctx), nil
				case "select":
					return b.SelectTab(ctx, in.TabID)
				case "close":
					return b.CloseBrowserTab(ctx, in.TabID)
				}
				return "", fmt.Errorf("未知 action %q(open/list/select/close)", in.Action)
			}),
		types.NewTool("browser_action",
			"操作/观察一个浏览器标签页(tabId 必填,browser_tab 的 list 可查)。"+
				"navigate=打开网址并等加载;read=读页面(mode=text/html/elements/links/element/frames,selector 只读该子树);"+
				"screenshot=截图(fullPage/selector/zoom;note 必填);filmstrip=连续多帧截图(seconds 秒内 frames 帧,默认 3 秒 4 帧,帧数限 2-6,看加载/动画/过渡过程);eval=页面内执行 JS(已注入 __ezOne/__ezAll,可 await);"+
				"console=读/清控制台;network=读请求(index 省略给清单);upload=给 <input type=file> 传本机文件。"+
				"参数含义见各字段;选型与坑见 <tool-guide>,手册 load_skill browser。",
			func(ctx context.Context, in *browserActionArgs) (string, error) {
				switch in.Action {
				case "navigate":
					return b.NavigateBrowser(ctx, in.TabID, in.URL, in.TimeoutMs)
				case "read":
					return b.ReadBrowser(ctx, in.TabID, in.Mode, in.Selector, in.Chars, in.TimeoutMs)
				case "eval":
					return b.EvalBrowser(ctx, in.TabID, in.JS)
				case "console":
					return b.ConsoleBrowser(ctx, in.TabID, in.Mode, in.ErrorsOnly)
				case "network":
					return b.NetworkBrowser(ctx, in.TabID, in.Index, in.Filter, in.ErrorsOnly)
				case "screenshot":
					return b.ScreenshotBrowser(ctx, in.TabID, in.FullPage, in.Selector, in.Zoom, in.Note, in.TimeoutMs)
				case "filmstrip":
					return b.FilmstripBrowser(ctx, in.TabID, in.Seconds, in.Frames, in.Note, in.TimeoutMs)
				case "upload":
					return b.UploadBrowser(ctx, in.TabID, in.Selector, in.Files)
				}
				return "", fmt.Errorf("未知 action %q(navigate/read/eval/console/network/screenshot/upload)", in.Action)
			}),
	}
}

/* BrowserGuide 是共享浏览器“什么场景走哪个动作”与核样式的正确姿势。 */
func BrowserGuide() string {
	return "<tool-guide>\n" +
		"# 共享浏览器 browser_tab / browser_action（真实 Chromium，用户实时共见）\n" +
		"- 查资料、操作网页走这里（与 terminal 分工：那是本机命令）。\n" +
		"- 提到标签说 **label**（标签条上那行「网页标题 · 标签名」）；建标签 name 起可认的（查竞品、看文档）；" +
		"入口 <$supper_url>browser://标签id</$supper_url>。\n" +
		"- 观察用 read（给 selector 限定区域；mode=text 找不到就 mode=elements 探结构），改页面/点击用 eval，" +
		"报错看 console，接口看 network。看加载/动画/过渡过程用 filmstrip（seconds 秒内 frames 帧，默认 3 秒 4 帧，帧数限 2-6）。\n" +
		"- 核样式/坐标/可见性用 eval 读 getComputedStyle/getBoundingClientRect，别靠截图猜；改过 zoom/transform 用完置空。\n" +
		"- 首次打开/冷启动很慢：timeoutMs 给 600000，别用默认 20s 当失败。\n" +
		"- 用户接管后写操作会先弹「接管请求」审批框：用户同意则本次调用继续（接管锁释放），拒绝则返回用户拒绝（停下如实告知，不要反复请求）；只读操作照常可用。\n" +
		"- 完整手册（读文本报错退路、links 淹没、null 判空等）：load_skill browser。\n" +
		"</tool-guide>"
}
