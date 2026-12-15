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
	b.WriteString("（清单以此为准，不要读取 apps 目录或 app.quick 来发现应用；应用由 save_app 构建。" +
		"定位：快应用是把会反复执行的流程固化成用户能直接打开、直接看结果的应用——典型是某套每次都要 AI 跑几十轮的固定流程（巡检、日报、批量检查之类），固化后人一点即用，不再经 AI。" +
		"一次性产物不是快应用：用户要一张架构图、一个页面、一份报告、一个临时脚本，直接 write_file 出文件交付；流程只跑一次、或用户没要\"应用\"，都不要往快应用上靠。拿不准就先出文件，用户提出要反复用再固化。\n" +
		"- 交付给用户的快应用入口：<$supper_url>app://快应用名</$supper_url>（名称即下方清单里的快应用名；格式错不会渲染成可点击入口，务必照抄）。\n" +
		"- 使用某个应用前先 load_app(name) 读它的调用文档：只有文档含「Agent 调用」一节（清单标〔可调用〕）才可按文档调用，否则仅面向用户，不要臆造接口；已有应用能满足就先复用，不要重复造功能相同的应用。\n" +
		"- 目录约定：前端由 save_app 写，后端脚本等额外文件用 write_file 补进同目录（见 quick-app 技能），不要手改其他快应用的文件。\n" +
		"- 增删改进 <resource_change>；当前清单（每轮现查）：")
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
