/*
共享终端工具组(term_tab / term_action):AI 与用户共写魔法看板里的同一批
终端,全局共享——任何会话都能操作全部终端(个人助手语义)。

与 terminal(filetools 的独立进程一次性命令)的分工:terminal 会**阻塞到
命令结束**(或超时),适合一次性的构建/下载;本组是持久、可见、可交互的
共享终端,term_action send 写完**等输出静默(最多 10 秒)就把这次命令的
输出带回**,长驻命令到点先返回、续读用 read。真要等一个长任务跑完,用
terminal,别往共享终端发 sleep 去"等"。

依赖倒置:tools 只依赖 TermIO 接口,由 service.TerminalService 实现
(service 已 import tools,反向引用会循环)。
*/
package tools

import (
	"context"
	"fmt"

	"github.com/xuanlv2002/ezloop/types"
)

/*
	TermIO 是共享终端服务的能力面(service.TerminalService 实现)。

ctx 透传本轮上下文。返回统一为 termResult JSON:id/name/desc/output/note(清单另见 ListTermsJSON)。
*/
type TermIO interface {
	/* NewTerm 新建终端(name 简短标识,desc 用途描述),返回终端状态 JSON */
	NewTerm(ctx context.Context, name, desc string) (string, error)
	/* SendTerm 把 command 原样写进终端（等价人打字），waitMs 内静默即返回新增输出 */
	SendTerm(ctx context.Context, id, command string, waitMs int) (string, error)
	/* ReadTerm 读终端日志一段（from=绝对行号 1 基，offset=从末尾往回数行，truncate=单行截断） */
	ReadTerm(ctx context.Context, id string, lines, offset, from, truncate int) (string, error)
	/* CloseTerm 关闭终端,返回 {"id":..,"closed":true} */
	CloseTerm(id string) (string, error)
	/* ListTermsJSON 终端清单(JSON 数组,条目含 id/name/desc/origin) */
	ListTermsJSON() string
}

/*
	TermTabActions / TermActionActions 是两个工具各自的全部 action——与下面

switch 分支同源维护；安全策略表（DefaultToolRules）的键必须与它一一对应，
由 TestToolRulesCoverActions 校验。
*/
var TermTabActions = []string{"new", "list", "close"}
var TermActionActions = []string{"send", "read"}

type tabArgs struct {
	Action string `json:"action" desc:"new=新建终端;list=列出全部终端;close=关闭终端"`
	Name   string `json:"name,omitempty" desc:"new:终端名,显示在看板标签上——起个用户一眼能认出来的(如 build-server、日志监控),别用 t1/test"`
	Desc   string `json:"desc,omitempty" desc:"new:终端描述,详细说明用途(可选)"`
	TabID  string `json:"tabId,omitempty" desc:"close:要关闭的终端 id"`
}

type actionArgs struct {
	Action   string `json:"action" desc:"send=把 command 原样打进终端并回传这次的新输出;read=按行号读终端日志"`
	TabID    string `json:"tabId" desc:"目标终端 id(term_tab 的 list 可查;必须显式指定,没有最近使用兜底)"`
	Command  string `json:"command,omitempty" desc:"send:要键入的文本(等价人打字,原样写入后补回车);\\u0003=Ctrl+C(纯控制输入原样写、不补回车)"`
	WaitMs   int    `json:"waitMs,omitempty" desc:"send:最多驻留多少毫秒采集输出,默认 1000;150ms 无新字节即提前返回。长任务/交互给 0 用默认,想多等一会儿就调大(上限 10000)"`
	Lines    int    `json:"lines,omitempty" desc:"read:返回多少行，默认 100，上限 300"`
	From     int    `json:"from,omitempty" desc:"read:绝对行号(1 基,含)——“从第几行开始读”;增量就读上次 range 的末行号+1"`
	Offset   int    `json:"offset,omitempty" desc:"read:从末尾往回跳过多少行(不是从开头往前);不知道行号时用它翻页"`
	Truncate int    `json:"truncate,omitempty" desc:"read:单行超过 N 字符时截断并标出原长,默认 0 不截断"`
}

/* SharedTerm 构造 term_tab / term_action(t 为 nil 返回 nil,测试装配可不注入)。 */
func SharedTerm(t TermIO) []types.Tool {
	if t == nil {
		return nil
	}
	return []types.Tool{
		types.NewTool("term_tab",
			"共享终端标签管理(全局共享,用户在看板里实时可见可接管)。"+
				"new=新建终端(name 简短标识,desc 用途描述)返回 id;list=列出全部终端(含用户手开的);close=关闭终端(tabId,结束 shell 进程树)。"+
				"返回 id/name/desc/origin(list 为数组;close 为 {id,closed})。",
			func(ctx context.Context, in *tabArgs) (string, error) {
				switch in.Action {
				case "new":
					return t.NewTerm(ctx, in.Name, in.Desc)
				case "list":
					return t.ListTermsJSON(), nil
				case "close":
					return t.CloseTerm(in.TabID)
				}
				return "", fmt.Errorf("未知 action %q(new/list/close)", in.Action)
			}),
		types.NewTool("term_action",
			"操作一个已有的共享终端(tabId 必填,term_tab 的 list 可查)。输出对用户实时可见,cd/环境变量跨命令有效。"+
				"send=把 command 原样打进去(等价人打字:写入后补回车),最多驻留 waitMs(默认 1000)采集新增输出;\\u0003 发 Ctrl+C。不返回退出码。"+
				"read=按绝对行号读终端日志(lines 行数,from 起始行号 1 基,offset 从末尾倒数,truncate 单行截断)。"+
				"结果含 output 与 atPrompt(true=shell 已回到提示符)。"+
				"何时用 send 还是 terminal、怎么读日志与接管——见 <tool-guide>;细节 load_skill term。",
			func(ctx context.Context, in *actionArgs) (string, error) {
				switch in.Action {
				case "send":
					return t.SendTerm(ctx, in.TabID, in.Command, in.WaitMs)
				case "read":
					return t.ReadTerm(ctx, in.TabID, in.Lines, in.Offset, in.From, in.Truncate)
				}
				return "", fmt.Errorf("未知 action %q(send/read)", in.Action)
			}),
	}
}

/*
TermGuide 是共享终端的使用场景与选型（描述只说“是什么”，这里说“何时用”）。

工具描述列动作与参数，但“该走哪个动作”是一个判断题（几秒能否跑完），
归这里；以后改超时策略或占用规则，只改这一个函数。
*/
func TermGuide() string {
	return "<tool-guide>\n" +
		"# 共享终端 term_tab / term_action（用户实时可见、可随时接管）\n" +
		"- 什么时候用：**用户需要看见过程**（构建、下载、装依赖、测试套件、dev server、容器）或要交互/长驻的命令 → 共享终端；几秒就完的一次性命令（ls、git status）→ terminal。\n" +
		"- 提到终端说它的 **name**（看板标签上的名字），别只说 id；建终端 name 起一眼能认出来的（build-server、日志监控）。" +
		"交付入口 <$supper_url>term://终端id</$supper_url>。\n" +
		"- send 是打字（原样写入 + 回车），到 waitMs 就返回已产出的部分；结果里 atPrompt:true 表示命令跑完了（直接看结果，不要 sleep 死等）；" +
		"之后用 read 从上次末行号 +1 接着读。\n" +
		"- 用户接管后 send 会先弹「接管请求」审批框：用户同意则本次调用继续（接管锁释放），拒绝则返回用户拒绝（停下如实告知，不要反复请求）；read 仍可用。\n" +
		"- 完整手册（读日志、退出码、交互程序、装依赖前测网络等）：load_skill term。\n" +
		"</tool-guide>"
}
