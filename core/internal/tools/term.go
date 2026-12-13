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
	"strings"
	"time"

	"github.com/xuanlv2002/ezloop/types"
)

/* termResultMaxWait 是 result 单次等待的上限：工具调用不能挂太久，长任务分多次查。 */
const termResultMaxWait = 30 * time.Second

/*
	TermIO 是共享终端服务的能力面(service.TerminalService 实现)。

ctx 透传本轮上下文。返回统一为 termResult JSON:id/name/desc/exited/output/note(清单另见 ListTermsJSON)。
*/
type TermIO interface {
	/* NewTerm 新建终端(name 简短标识,desc 用途描述),返回终端状态 JSON */
	NewTerm(ctx context.Context, name, desc string) (string, error)
	/* SendTerm 发送命令/原始键入(id 必填),等输出静默后把这次命令的输出一并返回 */
	SendTerm(ctx context.Context, id, command string) (string, error)
	/* ReadTerm 读终端一段（默认末尾 100 行；from=绝对行号 1 基，offset=从末尾往回数行，二选一） */
	ReadTerm(ctx context.Context, id string, lines, offset, from int) (string, error)
	/* RunTerm 发出命令并立即返回任务 id(不等跑完;长任务用这个) */
	RunTerm(ctx context.Context, id, command string) (string, error)
	/* TermJobResult 取 run 任务的状态:跑完给一页输出+退出码,没跑完给进度尾部;wait>0 时最多等这么久;lines/offset 同 read 分页 */
	TermJobResult(ctx context.Context, id, jobID string, wait time.Duration, lines, offset int) (string, error)
	/* CloseTerm 关闭终端,返回 {"id":..,"closed":true} */
	CloseTerm(id string) (string, error)
	/* ListTermsJSON 终端清单(JSON 数组,条目含 id/name/desc/origin/exited) */
	ListTermsJSON() string
}

/*
	TermTabActions / TermActionActions 是两个工具各自的全部 action——与下面

switch 分支同源维护；安全策略表（DefaultToolRules）的键必须与它一一对应，
由 TestToolRulesCoverActions 校验。
*/
var TermTabActions = []string{"new", "list", "close"}
var TermActionActions = []string{"send", "read", "run", "result"}

type tabArgs struct {
	Action string `json:"action" desc:"new=新建终端;list=列出全部终端;close=关闭终端"`
	Name   string `json:"name,omitempty" desc:"new:终端名称,简短标识(如 build-server、日志监控),term_tab list 与看板中展示"`
	Desc   string `json:"desc,omitempty" desc:"new:终端描述,详细说明用途(可选)"`
	TabID  string `json:"tabId,omitempty" desc:"close:要关闭的终端 id"`
}

type actionArgs struct {
	Action  string `json:"action" desc:"run=发出命令立即返回任务id(长任务用这个,不阻塞);result=查 run 任务的状态与结果;send=发送命令并等输出静默返回(短命令用);read=读取终端末尾 n 行"`
	TabID   string `json:"tabId" desc:"目标终端 id(term_tab 的 list 可查;必须显式指定,没有最近使用兜底)"`
	Command string `json:"command,omitempty" desc:"send/run:要发送的命令;send 里原始键入 \\u0003=Ctrl+C 中断(纯控制输入不补回车)"`
	Lines   int    `json:"lines,omitempty" desc:"read/result:返回多少行，默认 read=100、result 完成=200(运行中=30);单页上限 300"`
	Job     string `json:"job,omitempty" desc:"result:run 返回的任务 id"`
	WaitMs  int    `json:"waitMs,omitempty" desc:"result:任务没跑完时最多等多少毫秒(默认 0 立即返回;短任务给 5000-20000 可一次调用直接拿到结果,省一次轮询)"`
	From    int    `json:"from,omitempty" desc:"read/result:绝对行号(1 基,含)——“从第几行开始读”,符合直觉;给了就忽略 offset"`
	Offset  int    `json:"offset,omitempty" desc:"read/result:从末尾往回跳过多少行(不是从开头往前);返回的 nextOffset 就是该传的值。不知道行号时用它翻页"`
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
				"返回 id/name/desc/origin/exited(list 为数组;close 为 {id,closed})。",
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
				"run=发命令并立即返回 job id(不等跑完);result=取 run 的结果(job 必填,waitMs 可在本次调用里顺手等一会);"+
				"send=发命令并等输出静默(最多 10 秒)后返回,\\u0003 可发 Ctrl+C;read=读终端的一段(lines 行数,from 绝对行号或 offset 从末尾往回数)。"+
				"返回 output(已整理的文本)、problems(带行号的 error/fail 行)、totalLines/range/nextOffset;run/result 另有 job/state/exitCode。"+
				"何时用 run 何时用 send、怎么读日志、占用与接管——见 system 的 <tool-guide>。",
			func(ctx context.Context, in *actionArgs) (string, error) {
				switch in.Action {
				case "send":
					return t.SendTerm(ctx, in.TabID, in.Command)
				case "read":
					return t.ReadTerm(ctx, in.TabID, in.Lines, in.Offset, in.From)
				case "run":
					return t.RunTerm(ctx, in.TabID, in.Command)
				case "result":
					if strings.TrimSpace(in.Job) == "" {
						return "", fmt.Errorf("result 需要 job(run 返回的任务 id)")
					}
					wait := time.Duration(in.WaitMs) * time.Millisecond
					if wait > termResultMaxWait {
						wait = termResultMaxWait
					}
					return t.TermJobResult(ctx, in.TabID, in.Job, wait, in.Lines, in.Offset)
				}
				return "", fmt.Errorf("未知 action %q(run/result/send/read)", in.Action)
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
		"- 选哪个动作只看一条：**这条命令几秒内能跑完吗**。能 → terminal（同步等结果）；" +
		"不能 → term_action run（下载、装依赖、构建、测试套件、dev server、容器）。terminal 超时说明命令太长，换 run，不要调大超时。\n" +
		"- run 发出即返回 job id，可以先做别的，再 result 取（短任务给 waitMs 一次拿到）。\n" +
		"- **终端已有任务在跑时不要 send**：命令会排进它的输入流造成交错，先 result 等它结束。\n" +
		"- 输出已整理过（去回显与提示符、重复行折叠）：失败先看 problems（带行号），不要通读全量日志；" +
		"要读某段用 from（绝对行号），不知道行号才用 offset 从末尾往回翻。\n" +
		"- 用户接管后你的调用返回「用户已接管」：停下并如实告知，不要重试抢回。\n" +
		"- 终端被 AI 锁住期间用户输入被屏蔽（人只能点「接管」）；锁保持到本轮结束或用户接管，不必担心途中被别人抢走。\n" +
		"- 装依赖（npm/pip/cargo 等）前先花几秒测网络（`npm ping` 或 `curl -I --max-time 5 <registry>`）：" +
		"不通或明显很慢就先告知用户、换镜像或跳过——直接跑安装大概率干等一轮。\n" +
		"</tool-guide>"
}
