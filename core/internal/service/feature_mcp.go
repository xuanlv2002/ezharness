/* MCP 功能：guide-mcp（MCP 服务清单 + 入口指针；调用由 mcp hook 的 mcp_router 提供）。 */
package service

import (
	"context"
	"strings"

	"github.com/xuanlv2002/ezloop/hook"

	"ezharness/core/internal/hooks"
	"ezharness/core/internal/osfs"
)

func mcpFeatureGuides(env featureEnv) []hook.Hook {
	fsys := env.s.Fsys
	return []hook.Hook{hooks.NewFuncGuide("guide-mcp", func() string { return mcpGuide(fsys) })}
}

/*
mcpGuide MCP 服务清单段：列出全部已配置的 server——启用的带描述，停用的只列
名字并标注「已停用」（存在但不可调用；mcp_router 调它会拒绝）。与技能的清单
处理一致：有/没有（是否配置）与启用/停用是两件事，停用的不是不存在。
调用纪律见 mcp_router 工具指南，页面/脚本直调的用法唯一归属在 open-api 技能。
*/
func mcpGuide(fsys osfs.OS) string {
	f := loadMcpFileOrNil(context.Background(), fsys)
	var b strings.Builder
	b.WriteString("<tool-guide>\n# MCP\n")
	b.WriteString("（MCP 服务清单即其他提示中提到的 <mcp> 段，以此为准，不要读取 mcp.json 来发现；经 mcp_router 调用——用法见下方 mcp_router 工具指南；" +
		"页面/脚本直调走 open-api 技能；轮内变更见 <resource_change>）")
	if f == nil || len(f.Servers) == 0 {
		b.WriteString("\n（暂无 MCP 服务）")
	} else {
		var offNames []string
		for _, srv := range f.Servers {
			if !srv.IsEnabled() {
				offNames = append(offNames, srv.Name)
				continue
			}
			desc := srv.Description
			if desc == "" {
				desc = "（无描述）"
			}
			b.WriteString("\n- " + srv.Name + ": " + desc)
		}
		if len(offNames) > 0 {
			b.WriteString("\n未启用（不可调用，列名仅供识别，不要尝试）：" + strings.Join(offNames, "、"))
		}
	}
	b.WriteString("\n</tool-guide>")
	return b.String()
}
