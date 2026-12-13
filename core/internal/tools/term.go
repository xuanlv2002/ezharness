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
	NewTerm(name, desc string) (string, error)
	/* SendTerm 发送命令/原始键入(id 必填),等输出静默后把这次命令的输出一并返回 */
	SendTerm(ctx context.Context, id, command string) (string, error)
	/* ReadTerm 读终端一段（默认末尾 100 行；from=绝对行号 1 基，offset=从末尾往回数行，二选一） */
	ReadTerm(id string, lines, offset, from int) (string, error)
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
			"共享终端的标签管理(全局共享:任何会话都能操作全部终端,用户可在魔法看板实时看到并接管)。"+
				"action=new 新建终端(name 简短名称、desc 用途描述)并返回 id;action=list 列出全部终端"+
				"(用户手开的与 AI 新建的都在内,所有会话共享);action=close 关闭终端(tabId,结束 shell 进程树)。"+
				"返回 JSON:{id,name,desc,origin,exited}(list 为数组;close 为 {id,closed})。",
			func(_ context.Context, in *tabArgs) (string, error) {
				switch in.Action {
				case "new":
					return t.NewTerm(in.Name, in.Desc)
				case "list":
					return t.ListTermsJSON(), nil
				case "close":
					return t.CloseTerm(in.TabID)
				}
				return "", fmt.Errorf("未知 action %q(new/list/close)", in.Action)
			}),
		types.NewTool("term_action",
			"操作已存在的共享终端(tabId 必填,term_tab 的 list 可查)。与用户看板是同一会话:输出对用户实时可见,cd/环境变量跨命令有效。"+
				"**命令该走哪个动作,看它几秒内能不能跑完**:"+
				"action=run 发出命令并**立即返回任务 id,不等它跑完**——会跑较久的都用它(下载、安装依赖、构建、测试套件、容器);"+
				"用户在看板里实时看得到进度,你不用干等,可以先做别的;随后 action=result 取最终结果。"+
				"action=result 查 run 任务(job 必填):跑完给**该命令的输出 + 退出码**,没跑完给已用时与进度尾部;"+
				"waitMs 可让它顺手等一会(短任务给 5000 左右,一次调用直接拿到结果,不用轮询)。"+
				"**输出已经为你整理好,可直接读**:已去除命令回显与结尾提示符,连续相同的行折叠成「⋯ 上一行重复 N 次」(构建/安装刷屏几百行警告时不再淹没真正错误);"+
				"**先看 problems 字段**:它把 error/fail/warn/panic/fatal/traceback 这类行拗出来、带本页行号,不必通读全量日志就知道错在哪;退出码非 0 而 problems 为空时再翻页看细节。"+
				"action=send 发送命令并等输出静默(最多 10 秒)把输出一并返回——只用于几秒内出结果的短命令、交互式输入(\\u0003=Ctrl+C 中断);输出同样经过整理并附带 problems;"+
				"到点没静默会带说明,这种情况说明你该用 run 而不是 send。"+
				"**同一终端有任务在跑时不能 send**:命令会排进它的输入流、输出交错。先 action=result 等它结束。"+
				"占用规则:AI 发命令即占用该终端(本轮内保持,轮结束自动释放),同一终端同一时刻只被一个会话操作;用户可随时接管,接管后你的操作返回「用户已接管」——如实告知用户并等待。"+
				"action=read 读终端一段(lines 默认 100、单页上限 300)——给的是**整理后**的视图(已去命令回显与提示符、重复行已折叠)并附本页 problems,适合看大段输出与实时进度;"+
				"**定位优先用 from**(绝对行号、1 基、含)最直观:「从第 500 行开始读 100 行」就写 from=500;不知道行号时用 offset(从末尾往回跳多少行,返回的 nextOffset 就是这个值)从后往前翻。"+
				"**不是增量**:重复读拿到的是同一份内容。返回里 totalLines/range 告诉你共多少行、本页是哪一段。"+
				"result 同理完成时给尾部 200 行并带 totalLines/range/nextOffset,可用 from 或 offset 取其他段。"+
				"返回 JSON:{id,name,desc,exited,output,note,totalLines,range,nextOffset,problems;run/result 另有 job,state(running|done),exitCode}。output 是**终端屏还原并整理后的多行文本**。",
			func(ctx context.Context, in *actionArgs) (string, error) {
				switch in.Action {
				case "send":
					return t.SendTerm(ctx, in.TabID, in.Command)
				case "read":
					return t.ReadTerm(in.TabID, in.Lines, in.Offset, in.From)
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
