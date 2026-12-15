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
var BrowserActionActions = []string{"navigate", "read", "eval", "console", "network", "screenshot", "upload"}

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
			"浏览器标签管理(真实 Chromium,画面镜像到工作区抽屉·浏览器页,用户实时共见可接管)。"+
				"action=open 新建标签并可选导航——name 是简短名称、desc 是详细描述,url 可选;"+
				"首次使用/冷启动较慢(无头模式还要拉本机 Chrome),timeoutMs 给 600000 不要用默认 20s;"+
				"action=list 列出全部标签(用户手动开的与 AI 新开的都在内,所有会话共享);"+
				"action=close 关闭标签(用完及时关,释放资源)。"+
				"返回 JSON:id/name/desc/origin/url/title/loading/label/note(close 为 {id,closed})。"+
				"label 是用户在标签条上看到的那一行(网页标题 · 标签名)——提到某个标签时用它,用户才对得上。",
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
				"navigate=打开网址并等加载。read=读页面(mode=text 正文/elements 可交互元素/html/links 链接清单/element/frames;selector 只读该子树——links 给了 selector 就只列该区块内的链接,穿透 shadow DOM 与同源 iframe)。"+
				"screenshot=截图(镜像视口;fullPage 截整页;selector 只截该元素并自动放大,zoom 1-4;note 必填)。"+
				"eval=在页面里执行 JS(已注入 __ezOne/__ezAll;顶层可 await,末尾表达式自动返回)。"+
				"read mode=text 建议给 selector(复杂页面整页取文本可能报错，退路是 mode=elements 先看结构或 eval 自己抠)。"+
				"console=读控制台(errorsOnly/mode=clear)。network=读请求(index 省略给清单)。upload=给 <input type=file> 传本机文件。"+
				"什么场景用哪个动作、怎么核样式、占用与接管——见 system 的 <tool-guide>。",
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
		"- 查资料、操作网页走这里（与 terminal 分工：那个是本机命令，这个是真实浏览器）。\n" +
		"- 跟用户提某个标签时说 **label**（返回里的字段，就是标签条上显示的那行「网页标题 · 标签名」），" +
		"只说 name 用户对不上——name 是你起的短名，界面上显示的是网页标题。\n" +
		"- 建标签时 name 起个能认出来的（查竞品、看文档），别用 b1/test。\n" +
		"- 交付浏览器标签入口时用 <$supper_url>browser://标签id</$supper_url>（id 来自 browser_tab 返回；格式错不会渲染成可点击入口）。\n" +
		"- 观察用 read（要子区域就给 selector，别读整页导航）；改页面、点按钮、填值用 eval；" +
		"控制台报错用 console；接口问题用 network。\n" +
		"- **read mode=text 永远先给 selector**：整页取文本在部分站点会报 \"Script failed to execute\"（现在报错会带 mode/selector 与降级建议）；" +
		"不知道结构就先 mode=elements 探一下，或 eval 里 __ezOne 自己抠。\n" +
		"- 找「某块里的链接/标题」：read mode=links 加 selector 限定到那个区块（如 #content_left），" +
		"别整页拉 a 标签——导航、推荐、页脚会混进来，搜索结果反而被淹没。\n" +
		"- 站点改版会让老选择器失效（百度结果块已不是 #content_left h3 a）：取不到就 mode=elements 看现在的结构，别反复换姿势猜。\n" +
		"- 首次打开/冷启动可能很慢：timeoutMs 给 600000，不要用默认 20s 然后当成失败。\n" +
		"- **核样式/坐标/可见性用 eval 读计算样式**（getComputedStyle、getBoundingClientRect）拿精确值，" +
		"不要靠反复截图猜。截图只用于看整体观感与小元素细节，且必须给 selector 并写 note；" +
		"同一画面不重复截。\n" +
		"- 改了 html/body 的 zoom/transform/filter 会持续偏移后续所有坐标与截图，" +
		"用完 eval 把它们置空。\n" +
		"- 用户接管后写操作返回「用户已接管页面」：停下并如实告知，不要重试抢回。" +
		"**只读操作照常可用**（read/screenshot/console/network/list）——用户接管期间想看页面现状，直接读，不用等释放。\n" +
		"- 页面被 AI 锁住期间用户输入被屏蔽（人只能点「接管」）；锁保持到本轮结束或用户接管。\n" +
		"- 界面操作走 DOM/选择器/键盘语义（如 __ezOne(sel).click()），不按截图估算的像素坐标点击——" +
		"DPI、缩放、多显示器都会让坐标漂移。截图只用于确认状态与观感。\n" +
		"- __ezOne 未命中返回 **null**：拿它取属性前先判空（`const el = __ezOne(sel); if (!el) ...`），" +
		"否则 getComputedStyle(null) 报的是难懂的 \"parameter 1 is not of type 'Element'\"。\n" +
		"</tool-guide>"
}
