# 认证与 OpenAPI

两枚令牌，两个独立的信任域：会话令牌给用户界面，OpenAPI 令牌给 agent 产物。OpenAPI 不认登录态、不弹登录、不注入进程环境。

## 一、两枚令牌

| | 会话令牌 | OpenAPI 令牌 |
| --- | --- | --- |
| 请求头 | `EzHarnessToken` | `EzHarnessOpenToken` |
| 谁用 | 桌面端 / CLI / 浏览器页面 | 脚本、快应用页面 / 后端、外部程序 |
| 权限 | 全量 `/api/*`（界面、设置、终端、工作区） | 只有 `/api/open/*`（模型直调、MCP、多媒体生成、服务清单、MCP 授权） |
| 从哪来 | 默认密码 login 签发 | `create_openapi_token` 工具或安全页生成（无默认，可命名、可吊销） |
| 存放 | 浏览器 localStorage；桌面端 / CLI 各自的凭证文件 | `<数据目录>/openapi.json`（0600，多枚清单） |
| 生命周期 | 持久，多端并存，可吊销 | 持久，随时吊销 |

**默认密码**：core 启动时确保 `<数据目录>/auth.json`（0600）里是默认密码 `ezharness` 的 bcrypt 哈希；缺失、损坏或仍是旧密码就重建哈希并清空旧会话。web / 桌面端 / CLI 启动时用默认密码静默换令牌，令牌各自保存，失效自动重登。桌面壳把页面交来的令牌存 `<应用根>/session.json`，供主进程的浏览器桥和 `coreFetch` 用。安全页可以看会话清单（客户端类型、来源 IP、登录时间、会话 id）并吊销任意一端。

**OpenAPI 令牌**：没有默认令牌。agent 需要调 `/api/open/*` 时用 `create_openapi_token` 生成，用户也可在安全页生成。令牌显式放进 `EzHarnessOpenToken` 请求头，脚本 / 页面 / 后端都可以明文保存。core 不注入环境变量，也不认会话凭证。MCP 的 `401 + needs_auth` 是 OAuth 授权问题，不是令牌失效。

**连接地址**：web 和桌面端固定跟随本机 core（`server.json`）；CLI 默认本机，`--server <主机:端口>` 可指定（无端口默认 5260）。core 目前只绑 `127.0.0.1`；login 的本机 Origin 校验也只放行回环来源。

## 二、浏览器自动请求的传输适配

只作用于会话面，OpenAPI 完全不参与。

- 页面 fetch 层的所有会话接口带 `EzHarnessToken` 头；令牌存 localStorage。
- `<img>`、`<video>`、PDF、页面导航这类浏览器自动发起的请求加不了自定义头——登录响应同时下发 HttpOnly cookie（`ez_token`，SameSite=Strict，与令牌同寿命一年）作资产传输。**cookie 只在只读 HTTP 请求（GET / HEAD：导航、图片、SSE）上生效**；状态变更接口必须带显式请求头，挡住同 host 其他端口页面借浏览器发起的 CSRF（cookie 按 host 生效、不看端口，SameSite 也挡不住跨端口）。
- WebSocket 握手虽然是 GET，但连上就能发命令，**不接受 cookie**：浏览器 WS 不能设自定义头，令牌走子协议 `new WebSocket(url, ["agent-auth", token])`（core 要求 `agent-auth` 排首位、令牌第二，校验后回显 `agent-auth`）；桌面桥这类非浏览器客户端走 `EzHarnessToken` 头。
- `/api/auth/login` 只接受本机页面发起：请求带 `Origin` 时，其 host 必须是回环地址且与 `Host` 一致（CLI / 桌面主进程不带 `Origin`，直接放行）。否则任意网站都能用一个无需预检的跨站 POST 换会话令牌。
- `/api/open/*` **不认** `EzHarnessToken`、`ez_token` cookie 或任何登录态；401 只表示 OpenAPI 令牌问题，不会触发登录。

## 三、路由两面

```
免鉴权面（全量清单）：
  GET  /api/app/health        探活 {ok, boot, version}（入口程序附着判断）
  POST /api/auth/login        默认密码换会话令牌（三端启动时静默调用）
  GET  /api/open/sdk.js       SDK（本身无秘密）
  GET  /apps/*                快应用静态页（页面无秘密，令牌在页面自己的调用里）

/api/*        会话面：EzHarnessToken 头 / WS 子协议，只读请求另认 cookie；跨源不放行
/api/open/*   OpenAPI 面：只认 EzHarnessOpenToken 头，跨源放行（CORS *），不认会话凭证
```

OpenAPI 面放行跨源是为了 `file://` 直开的页面和外部脚本——浏览器对 `file://` 的 origin 判为 `null`，会先发 CORS 预检；gin 按 method 匹配路由，预检必须显式挂 OPTIONS 通配路由（`router.go` 的 `r.OPTIONS("/api/open/*path", corsOpen())`）。OpenAPI 只认令牌头，不涉及 cookie。

界面用的 MCP 调用和多媒体生成走会话面（`/api/mcp/call`、`/api/media/*`）；`/api/open/*` 是同一能力给外部程序的独立入口，两面不共享认证。

## 四、端点

| 端点 | 作用 |
| --- | --- |
| `GET /api/auth/sessions` · `DELETE …/:id` · `POST /api/auth/logout` | 会话清单 / 吊销指定端 / 登出当前端（安全页） |
| `GET/POST /api/security/openapi-tokens` · `DELETE …/:id` | 令牌清单 / 生成命名令牌 / 吊销 |
| `GET /api/security/openapi-audit?limit=` | 最近 OpenAPI 调用审计（倒序） |
| `POST /api/open/model/call` | 直调大模型（`{prompt, model?, images?}` → `{result}`） |
| `POST /api/open/image\|audio\|video/call` | 文生图 / 语音合成 / 视频生成（异步任务，`wait_seconds` 默认 10、上限 60） |
| `GET /api/open/media/jobs` · `GET …/jobs/:id` | 最近任务清单 / 任务详情（完成带产物路径） |
| `POST /api/open/mcp/call` | 调 MCP 工具（`{server, tool, args}` → `{result}`；未授权回 `401 + needs_auth`） |
| `GET /api/open/mcp` | 已启用服务清单（名 / 描述 / 启用，不含连接配置） |
| `POST /api/open/mcp/oauth/start` · `GET …/status` · `POST …/cancel` | MCP OAuth：SDK / 脚本发起，授权本身由用户在浏览器完成 |

MCP 管理（配置读写、连接、探测、注销）和界面里的 MCP / 多媒体调用留在会话面——OpenAPI 令牌持有者看不到连接细节（env / header 可能带密钥）。

## 五、审计

只记 `/api/open/*`：每笔调用（含被拒的 401）一行 jsonl 落 `<数据目录>/audit/openapi.jsonl`——时间、端点、令牌 id / 名、状态码；超过 5MB 轮转为 `.1`（只留一代）。安全页倒序查看最近 100 条。会话面不审计。

<figure>
  <img src="../assets/security-tokens.png" alt="安全页的令牌、会话与审计" loading="lazy">
  <figcaption>安全页：OpenAPI 令牌、登录会话与调用审计</figcaption>
</figure>

## 六、SDK

`GET /api/open/sdk.js` 由 core 伺服（`controller/sdk.go` + `sdk.js`），随 core 版本走，不依赖前端构建：

```html
<script src="http://127.0.0.1:PORT/api/open/sdk.js"></script>
<script>
  ez.config({ token: 'openapi 令牌' })
  const text = await ez.model.call('…')
  const data = await ez.mcp.call('notion', 'search', { q: 'hi' })
  const { job } = await ez.gen.image('一张产品海报…', { image_size: '1024x1024' })
</script>
```

- 基址从脚本自身的加载地址推导：`file://` 直开、远程页面都能用。
- 令牌只经 `ez.config` 显式传入（请求头 `EzHarnessOpenToken`），请求不带 cookie；SDK 文件本身无秘密，所以敢免鉴权伺服。
- 脚本 / 后端 / 快应用用 `create_openapi_token` 生成令牌后由调用方明文保存；core 不注入环境变量。
- 快应用协议本身不出现令牌、鉴权、同源——协议只约定文件组织；对接 core 能力的方法都在 open-api 技能里。

## 七、边界

- core 一律绑 `127.0.0.1`。OpenAPI 令牌泄露的代价上限是「烧 LLM 额度、消耗多媒体配额、免审批调 MCP」，吊销即止损；生成另有每日配额封顶。
- 格式化（`POST /api/app/format`）= 恢复首次运行状态：`auth.json` 与 `openapi.json` 一并清空；默认密码重建，OpenAPI 令牌需要重新生成。
- 远程门户是预留方向：将来也只放行登录和 `/api/open/*`。

## 八、实现位置

| 层 | 文件 |
| --- | --- |
| 会话令牌 / 默认密码 / Origin 校验 | `core/internal/service/auth.go`、`controller/auth.go` |
| 中间件 `sessionAuth` / `openGuard` / `corsOpen` | `core/internal/controller/router.go` |
| OpenAPI 令牌 | `core/internal/service/openapi_token.go`、`controller/openapi.go` |
| OpenAPI 端点 | `router.go` 的 `open` 分组（handler 与会话面共用） |
| 审计 | `core/internal/service/audit.go` |
| SDK | `core/internal/controller/sdk.go`、`sdk.js` |
| 前端 | `SecurityView.svelte`、`lib/api.ts`（fetch 封装带 `EzHarnessToken`） |
| 桌面壳令牌保存 | `desktop/src/main/index.js`（`saveSessionToken` → `<应用根>/session.json`） |

---

上一篇：[工具速查](工具速查.md) · 下一篇：[计划](计划.md)
