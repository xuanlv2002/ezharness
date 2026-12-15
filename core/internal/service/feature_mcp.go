/* MCP 功能：guide-mcp（MCP 服务清单 + 入口指针；调用由 mcp hook 的 mcp_router 提供）。 */
package service

import (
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
mcpGuide MCP 服务清单段：只列服务与入口。调用纪律见 mcp_router 工具指南，
页面/脚本直调的用法唯一归属在 open-api 技能（机制）。
*/
func mcpGuide(fsys osfs.OS) string {
	lines := mcpListLines(fsys)
	var b strings.Builder
	b.WriteString("<tool-guide>\n# MCP\n")
	b.WriteString("（MCP 服务清单即其他提示中提到的 <mcp> 段，以此为准，不要读取 mcp.json 来发现；经 mcp_router 调用——用法见下方 mcp_router 工具指南；" +
		"页面/脚本直调走 open-api 技能；轮内变更见 <resource_change>）")
	if len(lines) == 0 {
		b.WriteString("\n（当前无已启用的 MCP 服务）")
	} else {
		for _, l := range lines {
			b.WriteString("\n" + l)
		}
	}
	b.WriteString("\n</tool-guide>")
	return b.String()
}
