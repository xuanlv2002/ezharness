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
	/* SendTerm 发送命令/原始键入(id 必填),等命令跑完（最多 10 秒）后返回这次命令的输出与退出码;
	   长驻命令到点先返回「还在跑」，后续用 ReadTerm 看 */
	SendTerm(ctx context.Context, id, command string) (string, error)
	/* ReadTerm 读终端一段（默认末尾 100 行；from=绝对行号 1 基，offset=从末尾往回数行，二选一） */
	ReadTerm(ctx context.Context, id string, lines, offset, from int) (string, error)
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
	Name   string `json:"name,omitempty" desc:"new:终端名称,简短标识(如 build-server、日志监控),term_tab list 与看板中展示"`
	Desc   string `json:"desc,omitempty" desc:"new:终端描述,详细说明用途(可选)"`
	TabID  string `json:"tabId,omitempty" desc:"close:要关闭的终端 id"`
}

type actionArgs struct {
	Action  string `json:"action" desc:"send=发送命令并等它跑完(最多10秒)返回输出与退出码;read=读取终端末尾 n 行"`
	TabID   string `json:"tabId" desc:"目标终端 id(term_tab 的 list 可查;必须显式指定,没有最近使用兜底)"`
	Command string `json:"command,omitempty" desc:"send:要发送的命令;原始键入 \\u0003=Ctrl+C 中断(纯控制输入不补回车)"`
	Lines   int    `json:"lines,omitempty" desc:"read:返回多少行，默认 100，上限 300"`
	From    int    `json:"from,omitempty" desc:"read:绝对行号(1 基,含)——“从第几行开始读”;给了就忽略 offset"`
	Offset  int    `json:"offset,omitempty" desc:"read:从末尾往回跳过多少行(不是从开头往前);返回的 nextOffset 就是该传的值。不知道行号时用它翻页"`
}

/* SharedTerm 构造 term_tab / term_action(t 为 nil 返回 nil,测试装配可不注入)。 */
func SharedTerm(t TermIO) []types.Tool {
	if t == nil {
		return nil
	}
	return []types.Tool{
		types.NewTool("term_tab",
			"共享终端的标签管理(全局共享,用户在看板里实时看到并可直接接管)。"+
				"new=新建终端(name 简短标识,desc 用途描述)并返回 id;list=列出全部终端(含用户手开的);close=关闭终端(tabId,结束 shell 进程树)。"+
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
				"send=发命令并等它跑完(最多 10 秒)后返回这次命令的输出与退出码;长驻命令(构建/dev server)到点先返回「还在跑」。"+
				"\\u0003 可发 Ctrl+C。read=读终端的一段(lines 行数,from 绝对行号或 offset 从末尾往回数)。"+
				"返回 output(已整理的文本)、problems(带行号的 error/fail 行)、totalLines/range/nextOffset。"+
				"本机 shell 是 zsh(不是 bash):read -p 在 zsh 里是读 coprocess,不是提示符。"+
				"stdin 是真 TTY:用户接管后可直接跑 vim/ssh 等交互程序;AI 侧 send 每行是一条命令并等哨兵,不适合多步交互输入。"+
				"怎么读日志、占用与接管——见 system 的 <tool-guide>。",
			func(ctx context.Context, in *actionArgs) (string, error) {
				switch in.Action {
				case "send":
					return t.SendTerm(ctx, in.TabID, in.Command)
				case "read":
					return t.ReadTerm(ctx, in.TabID, in.Lines, in.Offset, in.From)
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
		"# 共享终端 term_tab / term_action（用户在看板里实时可见、可随时接管）\n" +
		"- 选哪个动作只看一条：**用户需要看见过程吗**。不需要（ls、git status 这类几秒就完的）→ terminal；" +
		"需要（构建、下载、装依赖、测试套件、dev server、容器）→ 共享终端 term_action send。\n" +
		"- send 会一直等到命令结束并给出**退出码**；跑超过 10 秒（构建、dev server 这类）先返回「还在跑」，" +
		"之后随时 read 看进度——不需要 job id，也不需要轮询接口。\n" +
		"- 输出已整理过（去回显与提示符、重复行折叠）：失败先看 problems（带行号），不要通读全量日志；" +
		"要读某段用 from（绝对行号），不知道行号才用 offset 从末尾往回翻。" +
		"send 的输出超过 260 行时只回头 40 + 尾 200 行（中间标「已省略」）：要找关键行就在终端里 grep -n 关键词，别指望 send 回全部。\n" +
		"- 命令落临时脚本后由 `\"$SHELL\" 脚本` 在子进程里执行：多行、引号、heredoc、注释都能写；脚本里的 exit/exec 只结束子进程，不会弄没终端。" +
		"cd/export/赋值这类只改 shell 状态的单行命令仍直接在交互 shell 里跑，跨命令有效。\n" +
		"- stdin 是真 TTY：用户接管后直接敲键盘就能跑 vim/ssh/read 等交互程序；AI 侧的 send 每次写一整行命令并等哨兵，不适合多步交互输入。\n" +
		"- 本机 shell 是 zsh：read -p 在 zsh 里是读 coprocess 而不是提示符。\n" +
		"- 用户接管后你的调用返回「用户已接管」：停下并如实告知，不要重试抢回。\n" +
		"- 终端被 AI 锁住期间用户输入被屏蔽（人只能点「接管」）；锁保持到本轮结束或用户接管，不必担心途中被别人抢走。\n" +
		"- 装依赖（npm/pip/cargo 等）前先花几秒测网络（`npm ping` 或 `curl -I --max-time 5 <registry>`）：" +
		"不通或明显很慢就先告知用户、换镜像或跳过——直接跑安装大概率干等一轮。\n" +
		"</tool-guide>"
}
