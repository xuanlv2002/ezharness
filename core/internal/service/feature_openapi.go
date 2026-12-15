/* OpenAPI 功能：create_openapi_token 工具 + guide-openapi（本机基址与入口指针）。 */
package service

import (
	"strconv"

	"github.com/xuanlv2002/ezloop/hook"
	"github.com/xuanlv2002/ezloop/types"

	"ezharness/core/internal/config"
	"ezharness/core/internal/hooks"
	"ezharness/core/internal/tools"
)

func openapiFeatureTools(env featureEnv) []types.Tool {
	if env.a.Openapi == nil {
		return nil
	}
	return []types.Tool{tools.OpenapiToken(func(name string) string {
		return env.a.Openapi.Create(name).Token
	})}
}

func openapiFeatureGuides(env featureEnv) []hook.Hook {
	return []hook.Hook{hooks.NewFuncGuide("guide-openapi", openapiGuide)}
}

/*
openapiGuide 本机 API 段：只保留动态事实（基址，端口来自配置）与
入口指针；端点/鉴权/模板/排错唯一归属在 open-api 技能。
*/
func openapiGuide() string {
	s := "<tool-guide>\n# 本机 OpenAPI\n" +
		"（core 本机 OpenAPI：脚本/快应用/外部程序直调大模型与 MCP 工具的通道。" +
		"写调用代码前先 load_skill 加载 open-api 技能拿端点与示例。" +
		"需要调用时先用 create_openapi_token 工具生成令牌，显式放进请求头；" +
		"不调用就不用生成。core 不注入环境变量。）"
	if base := localAPIBase(); base != "" {
		s += "\n基址：" + base + "/api/open/<路径>"
	}
	return s + "\n</tool-guide>"
}

/* localAPIBase 返回本机 API 基址（供 guide-openapi 告知完整地址；读不到配置返回空）。 */
func localAPIBase() string {
	cfg, err := config.Load()
	if err != nil || cfg.Port <= 0 {
		return ""
	}
	return "http://127.0.0.1:" + strconv.Itoa(cfg.Port)
}
