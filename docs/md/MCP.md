# MCP

MCP 让 agent 接入外部工具服务器：文件检索、GitHub、Notion、数据库、浏览器自动化，任何实现了 MCP 协议的服务器都行。ezharness 除了把 MCP 工具交给模型，也把同一批连接暴露成本机 API——页面、快应用、脚本可以直接调。

<figure>
  <img src="../assets/mcp.png" alt="MCP 服务器详情与工具" loading="lazy">
  <figcaption>一个 server 的连接状态、工具清单与参数说明</figcaption>
</figure>

## 一、传输与配置

| `type` | 说明 |
| --- | --- |
| `http` | StreamableHTTP，远程服务器常用 |
| `sse` | Server-Sent Events |
| `stdio` | 本地子进程，按 `command / args / env` 启动 |

配置在数据目录的 `mcp.json`：

```json
{
  "servers": [
    {
      "name": "filesystem",
      "description": "本机文件检索",
      "type": "stdio",
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "D:/work"],
      "env": {},
      "enabled": true,
      "allow": [],
      "oauth": { "enabled": false }
    }
  ]
}
```

- `enabled=false` 的服务器不装配、不连接。
- `allow` 只约束**模型**能调用哪些工具；直调 API 不受它限制。
- `oauth` 用于需要授权的远程服务器，保存 `client_id / client_secret / scopes / metadata_url` 等。

## 二、连接生命周期

- 保存配置后即时热替换，不需要重启 core。
- `mcp` hook 每轮 `OnLoop` 兜底重载，覆盖手改 `mcp.json` 的情况。
- 删除或禁用服务器会关闭连接。
- 连接是惰性的：`Connect` 失败会丢弃后重试一次；stdio 握手超时 10 秒即关闭子进程。
- 没有周期心跳。探活就是一次 `connect` 或 `tool_list`；失败返回 502，模型侧收到结构化错误文本。
- OAuth 未授权时返回 401 契约，前端据此弹授权。

## 三、模型侧只有一个工具

不管接了多少个服务器，模型能看到的外部入口只有一个 `mcp_router`：

| action | 行为 | 默认审批 |
| --- | --- | --- |
| `mcp_list` | 列出服务器 | 免审 |
| `tool_list` | 列出某服务器的工具 | 免审 |
| `tool_call` | 调用工具 | 审批 |

工具 schema 恒定：新增服务器不会改变工具签名，也不会让系统提示里的工具表膨胀。

服务清单在 `guide-mcp`（`<tool-guide>`，每轮现算）里，只列服务器；调用纪律在 `mcp_router` 工具指南，页面/脚本直调的用法归 `open-api` 技能。MCP 是基础能力，暂不允许关闭。

## 四、对外 API

直调 MCP、模型和多媒体生成都在 OpenAPI 面 `/api/open/*`：跨源放行，只认 `EzHarnessOpenToken`，不认会话凭证。见[认证与 OpenAPI](认证与OpenAPI.md)。

### 直调 MCP 工具

```http
POST /api/open/mcp/call
Content-Type: application/json
EzHarnessOpenToken: <令牌>

{
  "server": "filesystem",
  "tool": "search_files",
  "args": { "path": "D:/work", "pattern": "*.md" }
}
```

| 状态 | 含义 | 响应体 |
| --- | --- | --- |
| 200 | 成功 | `{ "result": "..." }` |
| 400 | 参数错误 | `{ "error": "..." }` |
| 401 | 需要授权 | `{ "error", "needs_auth", "server", "auth_url", "metadata_url" }` |
| 502 | 服务器失败 / 不可达 | `{ "error": "..." }` |

`args` 必须是 JSON 对象，不是字符串。

### 其他端点

| 方法 | 路径 | 面 | 用途 |
| --- | --- | --- | --- |
| GET | `/api/open/mcp` | OpenAPI | 已启用服务清单（名 / 描述 / 启用，不含连接配置） |
| POST | `/api/open/mcp/oauth/start` | OpenAPI | 发起授权 |
| GET | `/api/open/mcp/oauth/status` | OpenAPI | 查询授权状态 |
| POST | `/api/open/mcp/oauth/cancel` | OpenAPI | 取消授权流程 |
| GET / POST | `/api/mcp` | 会话 | 读取 / 保存服务器配置 |
| POST | `/api/mcp/connect` · `/disconnect` | 会话 | 手动连接 / 断开 |
| POST | `/api/mcp/call` | 会话 | 界面调 MCP（MCP 页试调） |
| POST | `/api/mcp/oauth/probe` · `/logout` | 会话 | 探测 / 登出 |

两边认证互不相通。

### 模型调用

```http
POST /api/open/model/call

{ "prompt": "...", "model": "可选", "images": ["可选"] }
```

返回 `{ "result": "..." }`。上限 4 张图、5 分钟超时。

### 快应用页面

页面引 `/api/open/sdk.js` 并用 OpenAPI 令牌初始化：`ez.mcp.call` 自动处理 401、弹出授权并重试。纯前端把令牌写进 `ez.config`；带后端的应用由后端实时取令牌，页面只请求自己的后端。后端在独立端口，属于跨源，需要自己返回 CORS 头。

## 五、最小调用示例

```bash
TOKEN='<令牌>'   # agent 用 create_openapi_token 生成；core 不注入 env
curl -s -H "EzHarnessOpenToken: $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"server":"filesystem","tool":"read_text_file","args":{"path":"D:/work/README.md"}}' \
  http://127.0.0.1:5260/api/open/mcp/call
```

## 六、设计取舍

- **连接池是全局单例**：所有会话、页面和 API 共用同一批连接，避免同一个服务器被重复拉起。
- **模型看到路由，代码看到工具**：模型侧 schema 恒定，直调 API 精确到 tool。
- **`allow` 只约束模型**：这是审批边界，不是服务器权限边界。
- **热加载优先于重启**：改配置、启停服务器、换令牌，都不需要重启进程。

## 七、实现位置

| 层 | 文件 |
| --- | --- |
| 配置、连接池、热加载、OAuth | `core/internal/service/mcp.go`、`mcp_auth.go` |
| HTTP | `core/internal/controller/mcp_controller.go` |
| `mcp_router` 装配 | `core/internal/service/agent_service.go` |
| 内建技能 | `core/internal/builtinskill/skills/mcp-build/`、`mcp-config/` |
| 前端 | `McpView.svelte` |

---

上一篇：[多媒体](多媒体.md) · 下一篇：[模型](模型.md)
