/*
callback 工具：agent 管理全局定时回调（callbacks.json）的唯一入口。
任务是资源——清单在 system 的 <callbacks> 段，轮内变更由
<resource_change> 报告；本工具负责增删改查、启停与立即运行。
*/
package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/callback"
)

/*
CallbackAPI 是工具所需的回调服务面（service 包实现；tools 不能反向
依赖 service，故用窄接口）。nil 时不注册该工具。
*/
type CallbackAPI interface {
	List() []callback.Task
	Create(ctx context.Context, in callback.CreateInput) (callback.Task, error)
	Update(ctx context.Context, id string, in callback.UpdateInput) (callback.Task, error)
	Delete(ctx context.Context, id string) error
	SetEnabled(ctx context.Context, id string, enabled bool) (callback.Task, error)
	RunNow(id string) error
}

/* callbackArgs 是 callback 工具的参数面。 */
/* CallbackActions：callback 工具的全部 action，与 switch 分支同源维护；
安全策略表的键必须与之一一对应（TestToolRulesCoverActions 校验）。 */
var CallbackActions = []string{"list", "create", "update", "delete", "enable", "disable", "run"}

type callbackArgs struct {
	Action      string                 `json:"action" desc:"list | create | update | delete | enable | disable | run"`
	ID          string                 `json:"id,omitempty" desc:"任务 ID（update/delete/enable/disable/run 必填；list 可省略）"`
	Title       string                 `json:"title,omitempty" desc:"标题（create 必填；update 传新值才改）"`
	Description *string                `json:"description,omitempty" desc:"描述（update 可传空串清空）"`
	Kind        string                 `json:"kind,omitempty" desc:"session | app | script（create 必填；update 可改）"`
	Enabled     *bool                  `json:"enabled,omitempty" desc:"是否启用；create 缺省 true"`
	Schedule    *callback.Schedule     `json:"schedule,omitempty" desc:"计划：{kind: once|interval|cron, at/every/cron}"`
	Session     *callback.SessionInput `json:"session,omitempty" desc:"会话目标：{mode: session|new, sessionId?, message}；session 缺省绑定当前会话，可用 sessionId 指定叶会话"`
	App         *callback.AppTarget    `json:"app,omitempty" desc:"快应用目标：{name,callback}；callback 是 app.quick callbacks[].name"`
	Script      *callback.ScriptTarget `json:"script,omitempty" desc:"脚本目标：{command}；在工作目录执行 shell 命令"`
}

/* Callback 返回定时回调工具；currentSession 用于绑定/标注当前叶会话。 */
func Callback(api CallbackAPI, currentSession func() string) types.Tool {
	return types.NewTool("callback",
		"管理定时回调（页面在「回调」模块）。三类任务："+
			"kind=session 定时向会话发消息（mode=session 发到 session.sessionId 指定的叶会话，缺省当前会话；到点正在跑轮会先被打断；该会话归档/compact 后任务失败），mode=new 每次新建会话；"+
			"kind=app 定时触发快应用（app.callback 填 app.quick 的 callbacks[].name，先用 load_app 看可用端点）；"+
			"kind=script 在工作目录执行 shell 命令（script.command 写完整命令）。"+
			"schedule：once {at:'2026-11-01 09:00'} | interval {every:'30m'} | cron {cron:'0 9 * * *'}（本机时区）。"+
			"create 需 title/kind/schedule 与对应目标；update 只改传入字段；list 看全部与下次时间；enable/disable 启停；run 立即执行一次（不改计划）；delete 连带触发记录。"+
			"一次性任务触发后转已完成，不再进 list 与 system 清单。每次触发（含失败）都写运行记录进通知栏。不要手改 callbacks.json。",
		func(ctx context.Context, in *callbackArgs) (string, error) {
			if api == nil {
				return "", errors.New("定时回调服务不可用")
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "list":
				return renderCallbackList(api.List(), currentSession()), nil
			case "create":
				t, err := api.Create(ctx, callback.CreateInput{
					Title: in.Title, Description: deref(in.Description), Kind: in.Kind,
					Enabled: in.Enabled, Schedule: derefSchedule(in.Schedule),
					Session: in.Session, App: in.App, Script: in.Script,
					BindSession: currentSession(),
				})
				if err != nil {
					return "", err
				}
				return "已创建定时回调 " + t.ID + "：" + t.Summary(), nil
			case "update":
				if in.ID == "" {
					return "", errors.New("update 需要 id")
				}
				up := callback.UpdateInput{
					Enabled: in.Enabled, Schedule: in.Schedule,
					Session: in.Session, App: in.App, Script: in.Script,
					BindSession: currentSession(),
				}
				if in.Title != "" {
					up.Title = &in.Title
				}
				if in.Description != nil {
					up.Description = in.Description
				}
				if in.Kind != "" {
					up.Kind = &in.Kind
				}
				if up.Title == nil && up.Description == nil && up.Kind == nil && up.Enabled == nil &&
					up.Schedule == nil && up.Session == nil && up.App == nil && up.Script == nil {
					return "", errors.New("update 至少给一个要改的字段")
				}
				t, err := api.Update(ctx, in.ID, up)
				if err != nil {
					return "", err
				}
				return "已更新定时回调 " + t.ID + "：" + t.Summary(), nil
			case "delete":
				if in.ID == "" {
					return "", errors.New("delete 需要 id")
				}
				if err := api.Delete(ctx, in.ID); err != nil {
					return "", err
				}
				return "已删除定时回调 " + in.ID, nil
			case "enable", "disable":
				if in.ID == "" {
					return "", errors.New(in.Action + " 需要 id")
				}
				on := strings.EqualFold(in.Action, "enable")
				t, err := api.SetEnabled(ctx, in.ID, on)
				if err != nil {
					return "", err
				}
				return "已" + map[bool]string{true: "启用", false: "停用"}[on] + "定时回调 " + t.ID + "，" + t.Summary(), nil
			case "run":
				if in.ID == "" {
					return "", errors.New("run 需要 id")
				}
				if err := api.RunNow(in.ID); err != nil {
					return "", err
				}
				return "已触发定时回调 " + in.ID + "（后台执行，不改变计划）", nil
			default:
				return "", fmt.Errorf("未知 action %q（list/create/update/delete/enable/disable/run）", in.Action)
			}
		})
}

/* CallbackGuide 是定时回调的启用时机（三类目标与 schedule 语法在描述里）。 */
func CallbackGuide() string {
	return "<tool-guide>\n" +
		"# 定时回调 callback\n" +
		"- 用户说「每天/每周/每隔一段时间做什么」、「到时候提醒我」时用它；一次性提醒也用 once。\n" +
		"- 会话任务默认绑当前会话（用户下次继续在这里看到结果）；要独立开启就在 mode=new。\n" +
		"- 建之前把计划与时点跟用户对一遍（时区按本机，别自己换算）；别建一个用户没要求的定时任务。\n" +
		"- 只要短期一次性的，任务触发后会自动转已完成，不必手动删。\n" +
		"</tool-guide>"
}

/* renderCallbackList 渲染任务清单（已完成的一次性任务不进；标注绑定当前会话的会话任务）。 */
func renderCallbackList(tasks []callback.Task, currentSession string) string {
	alive := make([]callback.Task, 0, len(tasks))
	for _, t := range tasks {
		if !t.Finished() {
			alive = append(alive, t)
		}
	}
	if len(alive) == 0 {
		return "暂无定时回调。用 action=create 创建。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "定时回调共 %d 个：", len(alive))
	for _, t := range alive {
		title := strings.ReplaceAll(strings.ReplaceAll(t.Title, "\r", ""), "\n", " ")
		b.WriteString("\n- [" + t.ID + "] " + title + "（" + t.Summary())
		if t.Kind == callback.KindSession && t.Session != nil &&
			t.Session.Mode == callback.ModeSession && t.Session.SessionID == currentSession {
			b.WriteString(" · 本会话")
		}
		if t.LastResult != "" {
			b.WriteString(" · " + t.LastResult)
		}
		b.WriteString("）")
	}
	return b.String()
}

/* deref 取指针字符串（nil 为空）。 */
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

/* derefSchedule 取指针计划（nil 为空计划，create 时校验会拒绝）。 */
func derefSchedule(p *callback.Schedule) callback.Schedule {
	if p == nil {
		return callback.Schedule{}
	}
	return *p
}
