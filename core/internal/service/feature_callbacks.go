/* 定时回调功能：callback 工具 + guide-callback（启用时机、计划语法与任务清单）。 */
package service

import (
	"context"
	"strings"
	"time"

	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/callback"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/tools"
)

func callbacksFeatureTools(env featureEnv) []types.Tool {
	if env.a.Callbacks == nil {
		return nil
	}
	return []types.Tool{tools.Callback(env.a.Callbacks, env.s.CurrentID)}
}

func callbacksFeatureGuides(env featureEnv) []hook.Hook {
	fsys, currentID := env.s.Fsys, env.s.CurrentID
	return []hook.Hook{hooks.NewFuncGuide("guide-callback", func() string {
		return callbacksGuide(context.Background(), fsys, currentID())
	})}
}

/* callbacksGuide 定时回调功能指南：启用时机、计划语法与当前任务清单。 */
func callbacksGuide(ctx context.Context, fsys osfs.OS, sessionID string) string {
	tasks := callback.LoadTasks(ctx, fsys)
	alive := make([]callback.Task, 0, len(tasks))
	for _, t := range tasks {
		if !t.Finished() {
			alive = append(alive, t)
		}
	}
	var b strings.Builder
	b.WriteString("<tool-guide>\n# 定时回调 callback\n")
	b.WriteString("- 用户说「每天/每周/每隔一段时间做什么」「到时候提醒我」时用它；一次性提醒也用 once。\n" +
		"- 会话任务默认绑当前会话；要独立开启就在 mode=new。\n" +
		"- 建之前把计划与时点跟用户对一遍（本机时区）；别建用户没要求的定时任务。\n" +
		"- 计划语法、各 kind 参数与注意点：load_skill callback。\n" +
		"（清单以此为准，不要读取 callbacks.json 来发现；已完成的一次性任务不进清单；轮内变更见 <resource_change>）")
	if len(alive) == 0 {
		b.WriteString("\n（暂无定时回调）")
	}
	callback.SortTasks(alive)
	topics := hooks.NewTopics(fsys).Load()
	for _, t := range alive {
		kind := "会话"
		switch t.Kind {
		case callback.KindApp:
			kind = "快应用"
		case callback.KindScript:
			kind = "脚本"
		}
		line := "\n- [" + t.ID + "] " + briefSeg(t.Title, 80) + "（" + kind + " · " + t.Schedule.Summary() + " · "
		switch t.Kind {
		case callback.KindSession:
			if t.Session == nil {
				line += "目标缺失"
				break
			}
			if t.Session.Mode == callback.ModeNew {
				line += "新建会话"
			} else if t.Session.SessionID == "" {
				line += "会话未绑定"
			} else {
				title := t.Session.SessionID
				for _, e := range topics {
					if (e.LeafID == t.Session.SessionID || e.ID == t.Session.SessionID) && e.Title != "" {
						title = e.Title
						break
					}
				}
				line += "会话 " + briefSeg(title, 60)
				if t.Session.SessionID == sessionID {
					line += "〔本会话〕"
				}
			}
		case callback.KindApp:
			if t.App == nil {
				line += "目标缺失"
				break
			}
			line += "快应用 " + t.App.Name + " · " + t.App.Callback
		case callback.KindScript:
			if t.Script == nil {
				line += "目标缺失"
				break
			}
			line += "脚本 " + briefSeg(t.Script.Command, 120)
		}
		if t.Enabled {
			line += " · 启用"
		} else {
			line += " · 停用"
		}
		if t.LastStatus != "" {
			line += " · 上次" + callback.StatusLabel(t.LastStatus)
		}
		if t.NextRunAt > 0 {
			line += " · 下次 " + time.UnixMilli(t.NextRunAt).Format("2006-01-02 15:04")
		}
		b.WriteString(line + "）")
	}
	b.WriteString("\n</tool-guide>")
	return b.String()
}
