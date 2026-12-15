/* 快应用功能：save_app / load_app 工具 + guide-apps（用法与当前应用清单）。 */
package service

import (
	"context"
	"strings"

	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
	"ezharness/core/internal/quickapp"
	"ezharness/core/internal/tools"
)

func appsFeatureTools(env featureEnv) []types.Tool {
	out := append([]types.Tool{}, tools.SaveApp(env.s.Fsys)...)
	return append(out, tools.LoadApp(env.s.Fsys))
}

func appsFeatureGuides(env featureEnv) []hook.Hook {
	fsys := env.s.Fsys
	return []hook.Hook{hooks.NewFuncGuide("guide-apps", func() string { return appsGuide(fsys) })}
}

/* appsGuide 快应用功能指南：用法规则 + 当前应用清单。 */
func appsGuide(fsys osfs.OS) string {
	apps := quickapp.Scan(context.Background(), fsys)
	var b strings.Builder
	b.WriteString("<tool-guide>\n# 快应用 save_app / load_app\n")
	b.WriteString("（清单以此为准，不要读取 apps 目录或 app.quick 来发现；应用由 save_app 构建。\n" +
		"- 什么时候用：把会反复执行的固定流程固化成应用（巡检、日报、批量检查）才做快应用；一次性产物（一张图、一个页面、报告、临时脚本）直接 write_file，不要往快应用上靠；拿不准先出文件。\n" +
		"- 入口 <$supper_url>app://快应用名</$supper_url>；调用前先 load_app(name)：只有文档含「Agent 调用」一节（清单标〔可调用〕）才可按文档调用，否则只面向用户；已有应用能先满足就复用。\n" +
		"- 目录约定与写法：load_skill quick-app。增删改进 <resource_change>；当前清单：")
	if len(apps) == 0 {
		b.WriteString("\n（暂无快应用）")
	} else {
		for _, a := range apps {
			b.WriteString("\n- " + a.Name)
			if a.Title != a.Name {
				b.WriteString("（" + a.Title + "）")
			}
			if a.Version != "" {
				b.WriteString(" v" + a.Version)
			}
			if a.Callable {
				b.WriteString("〔可调用〕")
			}
			if len(a.Callbacks) > 0 {
				names := make([]string, 0, len(a.Callbacks))
				for _, c := range a.Callbacks {
					names = append(names, c.Name)
				}
				b.WriteString("〔定时回调端点 " + strings.Join(names, "、") + "〕")
			}
			desc := a.Description
			if desc == "" {
				desc = "（无描述）"
			}
			b.WriteString("：" + desc)
		}
	}
	b.WriteString("\n</tool-guide>")
	return b.String()
}
