# 三分架构 · 分期开发进度

> 设计与分期总纲见 [docs/md/三分架构.md](docs/md/三分架构.md)。每期做完在此记录：改了什么、怎么验证。

## Phase 0 · 目录重划 — 已完成

frontend/ 整体迁入 core/（core 的内嵌 web 端，git mv 保留历史），构建链全部改路：

- `script/build.bat`、`dev.bat`、`dev.sh`、`sync-version.js`：frontend 路径 → core/frontend
- `.github/workflows/build.yml`：构建步骤路径
- `.gitignore`：删除两条死路径（裸 `node_modules`/`dist` 规则已覆盖）
- `core/embed.go` 注释、`docs/md/协同设计.md`、`docs/md/定时回调.md`：路径引用
- 新增 `docs/md/三分架构.md` 设计文档

验证：core/frontend `npm run build` ✓ → dist 拷入 core/web/dist ✓ → `go build` ✓

## Phase 1 · core 单实例地基 — 已完成

- **server.json**（应用根，无令牌）：`{port, pid, version, dataDir}`，core bind 成功后写入
  （`core/app.go` writeServerInfo），进程退出删除（clearServerInfo）；换代/格式化后按新端口重写。
  供入口程序（ezharness.exe/desktop）附着与探活。
- **版本注入**：`config.Version`（dev 构建 = "dev"），build.bat 与 CI 以
  `-X ezharness/core/internal/config.Version=<版本>` 注入；`/api/app/health` 回 `{ok, boot, version}`。
- **bind 仲裁**：端口 bind 成功者即主 core；抢不上时读 server.json 给出指路日志（可能已有实例）。
- **监听锁 127.0.0.1**：`config.Listen` 字段与 `normalizeListen` 全删（ezharness.json 的 listen 键
  自动被忽略），`ListenAddr(port)` 恒 127.0.0.1；设置页删除监听地址编辑，重启请求不再接受 listen。
- 测试：`go test ./internal/...` 全绿；冒烟（--root 临时目录）：health 带 version、server.json
  写入/退出清理、二次启动指路 ✓

## Phase 2 · 认证重构 — 已完成

- **core**（2a）：`service/auth.go`（auth.json：bcrypt 密码 + 多端持久会话）、
  `openapi_token.go` 重写（多枚命名令牌）、`audit.go`（/api/open/* jsonl 审计，5MB 轮转）、
  `controller/auth.go`（sessionAuth/openGuard 中间件、init/login/logout/sessions、
  安全页令牌与审计端点）；头名 EzHarnessToken / EzHarnessOpenToken；WS 子协议
  `["agent-auth", token]`（agent-auth 必须首位）；删 TokenStore、EZHARNESS_TOKEN 注入、
  日志入口 URL、/api/app/token、/api/auth/cookie、openapi 单令牌端点
- **前端**（2b）：LoginView（未初始化→设密码引导 / 已初始化→登录），令牌入 localStorage；
  App 登录门 + ez-auth-expired 失效回登；fetch 补关注入 EzHarnessToken；安全页新增
  OpenAPI 令牌/登录会话/审计三区；设置页删旧令牌区；sdk.js 与 open-api 技能改新头名
- **desktop**（2c）：删令牌随机生成与 env 注入；会话令牌存应用根 session.json，页面登录后
  经 ez:auth-token IPC 交主进程；coreFetch/浏览器桥带 EzHarnessToken；桥未登录时 3s 轮询
- **docs**（2d）：重写 docs/md/认证与openapi.md 为新模型
- 验证：go test ./internal/... 全绿（含新 auth/openapi/audit/中间件通道测试）；真二进制冒烟
  （init→token+cookie、头/cookie 通道、错密码 401、多端登录、openapi 令牌调 open 面过鉴权、
  审计落盘、重启会话仍有效、logout 撤销、SPA/新头名伺服）✓；desktop 三文件 node --check ✓

## Phase 3 · CLI（ezharness.exe）— 已完成

新 Go module `cli/`（ezharness/cli，纯 core 的 HTTP 客户端，不 import core 内部包）：

- **入口**：无参信息卡（300ms 短探活，双击运行等回车不闪退）、`-v`、`help`
- **子命令**：`server`（前台跟随，信号转发）/ `server --detach`（后台常驻）、
  `status`（纯键值，退出码 0/1）、`stop`（SIGTERM/taskkill，等 server.json 消失）、
  `logs`（尾部 40 行回放 + 跟随，换文件自动切）、`web`、`desktop`、
  `chat "一句话"`（流式打印，工具一行动作名，Ctrl+C 取消本轮，409 跟随现有轮）、
  `tui`（bubbletea：左分支右会话 + 输入框；Tab 切焦点、↑↓ 切分支自动 activate +
  重载历史 + 重订阅 SSE；replay.sync 重建运行中轮；空话题自助开分支）
- **ensureCore**：读 server.json → 探活 → 附着/拉起（轮询就绪上限 10s）
- **认证**：凭证文件（用户配置目录 ezharness/session.json）；首启终端引导设密码
  或登录，EzHarnessToken 头；SSE 子协议不需要（HTTP 头直传）
- **构建链**：build.bat / dev.bat / dev.sh / CI 均产出 ezharness(.exe)；CI 三平台
  构建并附到 Release（linux/macos 无安装包时的直接可用入口）
- 验证：真机冒烟——detached 拉起/status/stop 生命周期（server.json 随停清理）、
  信息卡、管道密码 init+登录、chat 发送失败路径干净退出、logs 跟随 ✓；TUI 渲染
  需真终端，留人工验
- 备注：本机 ~/codeProject/go.work 已加入 cli module（workspace 文件，不进仓库）

## Phase 4 · desktop 去父化 + 安装器 — 已完成

- **去父化**（desktop/src/main/index.js）：ensureCore 附着优先（读 server.json 定
  端口 → health → 已在跑直接附着，可能是 ezharness server 拉起的）；没跑则
  detached 拉起（stdio ignore + windowsHide），退出桌面壳不再杀 core（killCore
  删除，停止走 ezharness stop）；仅本进程拉起时保留崩溃检测（core 死 → 报错退出）。
  端口跟随：桥重连取 getPort()（core 换端口重启后桥自动跟上）。
- **打包布局**（electron-builder.yml）：executableName=ezharness-desktop（应用 exe
  改名避让 CLI 的 ezharness.exe；productName 不动——它决定 userData 目录名，改了
  丢老数据与密码）；core 与 cli 经 extraFiles 落安装根目录，三 exe 并排一条 PATH；
  产物名 ezharness-desktop-v*；coreDir() 改为应用 exe 同目录。
- **NSIS**（installer.nsh）：装完把 $INSTDIR 追加进 HKCU Environment\Path（标记位
  判重：同目录升级只写一次，换目录才追加；不做卸载清理——悬空项无害），
  广播 WM_SETTINGCHANGE；旧数据迁移宏保留。
- 验证：desktop dev 实测——附着既有 core ✓、无 core 时 detached 拉起 ✓、
  **桌面壳 kill -9 后 core 存活** ✓、ezharness stop 干净停 ✓；交叉打包 unpacked
  布局三 exe 并排 ✓（NSIS 脚本编译待 Windows/CI 首次构建验证）

## Phase 5 · 浏览器双后端 — 已完成

- **门面路由**（service/browser.go）：桥连接时走桥（桌面端真实浏览器 + 抽屉共见），
  否则走无头后端（`hd()` 判定，桥在连期间不切后端——标签属于各自后端）；
  截图落盘/image_loaded 标记抽成 `saveShots` 两后端共用。
- **无头后端**（service/browser_headless.go + browser_headless_scripts.go）：
  chromedp 驱动本机 Chrome/Edge/Chromium（headless、临时 profile、1280×900），
  探测顺序 macOS 应用目录 → Windows 标准安装路径 → PATH 命令；探测失败报
  agent 可读的安装指引（winget/brew/发行版）。能力面与桥对齐：start/navigate/
  read(text·html·elements·element·links·frames)/eval(深查询前置)/console/network/
  screenshot(viewport·fullPage 分段≤5·元素级)/upload(DOM.setFileInputFiles)/
  list/activate/close，标签状态 JSON 同构（含 output/note）。
- **核心坑与绕行**：chromedp v0.13.6/7 取消「跑过 Run 的派生上下文」会让该标签
  CDP 会话失去响应（纯 chromedp 复现确认）——`run()` 改为超时只放弃等待、
  不取消底层运行，命令按标签串行（sem）；父上下文首次 Run 预热以分配浏览器；
  静音 Chrome 新版枚举触发的 "could not unmarshal event" 良性日志。
- **生命周期**：core 退出/格式化时停浏览器并清临时 profile。
- 验证：`TestHeadlessBrowserFlow` 集成测试（本机有浏览器才跑）覆盖开标签→读正文→
  elements→eval 改 DOM→视口/元素截图→控制台采集→清单/快照→关标签 ✓；
  全量 `go test ./internal/...` 绿 ✓

## Phase 6 · 收尾（docs/CI/README）— 已完成

- README.md / README.en.md：架构段改为三 exe + 常驻 core（mermaid 重画，含
  浏览器桥/无头兜底、登录说明），文档索引加「三分架构」
- docs/index.html（在线文档站）：三分架构入网格/标签/DOCS 映射（01）
- docs/md/mcp设计.md：OpenAPI 头名改 EzHarnessOpenToken
- docs/md/三分架构.md：新增「远程形态（预留，当前不做）」——远程只有对话/模型/
  多媒体/MCP 可用，快应用与终端是本地回环语义，不做代理、如实标注部分可用
- CI：cli 构建落 release/dev/ezharness.exe（desktop extraFiles 按名取），另拷
  平台原生名（win 为 .exe）作直接下载入口；checksums.js 纳入裸名 ezharness
- 全量验证：core `go test ./internal/...` 绿、前端 build ✓、cli build ✓、
  安装器 unpacked 布局三 exe 并排（Windows/NSIS 编译由 CI 首次构建验证）

## Phase 7 · 全线复查修正 — 已完成

对 9903d85..69e58ae 全部改动逐个复查（样式/架构/正确性/AGENTS 规范/CI/本地脚本/三平台），
修正：

- **CLI 三平台**：`proc_win.go` 用了 Go `syscall` 不导出的 `DETACHED_PROCESS`，Windows 下
  编译失败（CI 会卡在 Build cli）——改为本地常量；`server --detach` 先 spawn 再
  ensureCore 会双起进程，改为只走 ensureCore；CI 的 Go 版本改为 1.26（cli 依赖要求）。
- **TUI**：`Init` 没启动 `waitForFrame`，SSE 帧从未被消费（首次发送后永远卡在"运行中"）；
  `sseStream` 的 done 通道被 stop 与 goroutine 双重 close（切分支可能 panic）、且 stop
  不取消请求——改 context 取消；用户消息本地回显与 loop_start 重放去重；SSE 错误经帧
  通道回主循环（消数据竞争）。
- **chat**：未过滤后台分身帧（输出串台、分身的 turn_end 会提前结束命令）。
- **认证**：OpenAPI 审计把被拒的 401 记成 200（先审计后写响应）——改顺序并加测试；
  cookie 只在只读 HTTP 请求（GET/HEAD）生效、WS 握手不接受 cookie（挡同 host 其他
  端口页面的 CSRF：cookie 不看端口，SameSite 也挡不住跨端口；WS 连上能发命令，
  浏览器侧必须走子协议令牌）；openapi 面保持原样；init/login 增加本机 Origin 校验
  （跨站页面不能抢先设密码，防 DNS 重绑定）。
- **前端**：SSE 仍用旧头名 X-EZ-Token（靠 cookie 才碰巧可用）——改 EzHarnessToken；
  登录门要求本页存在显式令牌（换端口后只剩 cookie 时直接回登录，而非半可用）；
  删掉重启跳转换端口时的 `?token=` 死代码（令牌不进 URL）。
- **desktop**：mac 的 extraFiles 落 `.app/Contents/` 而 exe 在 `Contents/MacOS`，coreDir
  之前找不到 core——按平台取父目录；端口跟随真正落地（getPort/pageBase/coreFetch 现读
  server.json，core 换端口重启后桥与新窗口自动跟上）；NSIS 安装/卸载前先停常驻 core
  （运行中的 exe 锁文件，否则覆盖/删除失败）。
- **无头浏览器**：桥接管时关掉无头实例（两套标签同用 b1/b2 编号，重连后会指错页面）；
  标签初始化失败时从清单摘除；控制台补未捕获异常与 Log 条目；网络明细补请求/响应头与
  响应体（与桥的能力面真正对齐），集成测试覆盖。
- **三平台/脚本**：CLI 交叉编译 linux/windows/darwin 均通过；CI 把 core 与 CLI 一起
  发布（linux/mac 无安装包时，裸下载的两个文件放同一目录即可 `ezharness server`）；
  build.bat 头部产物名、README 构建前置（Go 1.26+）与产物说明更新；
  `ezharness logs` 日志文件被截断时不再 panic。
- 文档同步：认证页免鉴权清单补 `/apps/*`、cookie 只读约束、init/login 的 Origin 限制；
  三分架构的 server.json/ensureCore 描述改为与实现一致。
- 复查补漏：审计清单空时回 `[]` 而非 null（安全页 `.length` 会炸）；登录页补齐
  表单样式（`.field/.primary/.err` 原本没有样式、`--ink2` 不存在）；页面启动时把
  已有令牌同步给桌面壳（session.json 丢失时不至于永远走无头）；README 中英安装段
  对齐三 exe / 产物名 / 纯 server 形态；CLI 信息卡在 Windows 双击时真正暂停、
  非终端密码读取保留空格；后台 core（Windows）用隐藏控制台启动；新增 CLI 单测
  （SSE 停止幂等/断开、TUI 帧合并）。

验证：core `go test ./internal/...` 全绿（含扩展后的无头集成测试）、
`go test -race`（controller/service/cli）全绿、前端 build ✓、cli 三平台交叉编译 ✓、
真机冒烟（init 403/登录、cookie 只读、审计 401、server/status/stop 生命周期）✓

## Phase 8 · 登录地址与安全页凭证 — 已完成

- **会话来源**：`Session` 增加 `ip`；init/login 记录 socket 地址（`RemoteIP`，
  `::1` 归一为 `127.0.0.1`），`GET /api/auth/sessions` 返回；旧会话无此字段时
  安全页显示"来源未知"。
- **安全页样式**：审批分组补可见说明与鼠标悬停；OpenAPI 令牌/登录会话/审计
  改为带分隔线的行式面板——令牌行显示名称、掩码与创建时间；会话行显示客户端
  类型（桌面端/浏览器/终端）、会话 id、来源 IP、登录时间；审计行显示方法、路径、
  令牌名、时间与状态（4xx/5xx 红色）。输入框与主按钮统一补样式。
- **desktop 登录地址**：登录页主窗增加服务器输入（默认当前 core，回环显示
  `localhost:5260`；web/宠物/通知/弹出窗不显示）。切换前经 IPC 探活目标 core，
  成功才改 base 并存 `desktop.json`，页面自行跳转；`coreFetch`、共享浏览器桥、
  快应用窗口统一走当前 base；切服务器清旧令牌并销毁挂在旧 core 上的附属窗。
  启动时记住的地址不可达自动回落本机 core 并清掉记录。顺手删除 before-quit 里
  已不存在的 `killCore()` 调用。
- **cli 登录地址**：`chat`/`tui` 支持 `--server <主机:端口>`；交互登录时先问
  服务器地址（回车用默认），管道/脚本不提问；`session.json` 增加 server 字段，
  换服务器自动要求重新登录；记住的远程不可达回落本机。TUI 标题显示实际地址。
- **文档**：认证与openapi、三分架构、README 中英补登录地址与会话来源说明。

验证：core `go test -count=1 ./internal/...` 全绿、cli `go test -count=1 ./...`
与 `go vet` 全绿、cli 三平台交叉编译 ✓、前端 build ✓、desktop 三个 JS
`node --check` ✓；`--server` 指向死端口返回"core 不可达"且不拉起本机 core ✓。
desktop 切换地址、Windows/NSIS 安装包留真机/CI 验证。

## Phase 9 · 默认密码与隐式登录 — 已完成

- **core**：启动时确保 `auth.json` 内是默认密码 `ezharness` 的 bcrypt 哈希
  （缺失/损坏/旧自定义密码则重建并清空旧会话）；删除 `/api/auth/init` 与
  `/api/auth/status` 及初始化引导，登录端点保留给三端静默换令牌；会话 cookie
  改为一年持久，浏览器重启后图片/PDF/视频仍可加载。
- **web**：删除 LoginView 与 App 登录门；`main.ts` 挂载前校验本地令牌，缺失或
  失效时用默认密码静默登录；`ez-auth-expired` 改为静默重登后刷新页面。
- **desktop**：移除登录页服务器切换残留（`desktop.json`、`ez:server-*` IPC、
  preload `server`、`reconnectBridge`）；固定跟随本机 `server.json`，令牌仍由
  页面登录后经 `ez:auth-token` 同步给主进程。
- **cli**：`chat`/`tui` 不再询问密码或地址，默认密码静默登录；`--server` 仍可
  显式指定 core；`session.json` 只存令牌；`go mod tidy` 移除不再直接使用的
  `golang.org/x/term`。
- **文档**：README 中英、[三分架构](docs/md/三分架构.md)、
  [认证与 OpenAPI](docs/md/认证与openapi.md) 同步默认密码与隐式登录。
- **CI**：新增 `test` job（前端构建、core/cli 测试与 vet、默认登录冒烟），
  三平台 `build` 依赖它；普通 push / PR 只跑测试，v* 标签或手动触发才出安装包。

验证：core `go test -count=1 ./internal/...` 与 `-race`（service/controller）全绿；
cli `go test -count=1 ./...`、`go vet`、三平台交叉编译 ✓；前端 `npm run build` ✓；
desktop 三个 JS `node --check` ✓。临时端口冒烟：init/status 404、默认密码登录 ✓、
错密码 401、auth.json 0600；headless Chrome 打开 web 端无登录页并自动生成 web
会话；cli `--server` 自动生成 cli 会话 ✓。

## Phase 10 · 安全页审批列表精修 — 已完成

- **行信息**：每条工具行显示一句用途说明；合并式工具（plan / callback / mcp 等）
  整行浅底作组头，展开后的逐 action 行缩进回白底。
- **控件**：分段控件从“大黑块”改为浅槽 + 淡蓝活动块；合并行和普通行统一显示
  「审批 / 免审」，不再一个宽一个窄，一键全审语义留在 tooltip 里。
- **修正**：`grep` 归回文件工具；`memory` / `model_call` 补说明并纳入稳定排序，
  不再缺描述且跑到系统自带组开头。

验证：前端 `npm run build` ✓；CDP 截图亮/暗主题、折叠/展开态 ✓。

## Phase 11 · OpenAPI 令牌工具 — 已完成

- 新增 `create_openapi_token` 工具：agent 需要调 `/api/open/*` 时自己生成，
  工具直接返回令牌，由 agent 明文写进脚本/快应用/配置；没有默认令牌。
- 安全页仍可生成/吊销；删除启动自动补令牌与“清单为空再补”逻辑。
- 安全页凭证列表修复：三个请求误写成 `.then(json<…>())`，改为 `.then(json<…>)`
  后令牌/会话/审计正常显示。

验证：core 测试与 vet 全绿；前端 build ✓。

## Phase 12 · OpenAPI 与会话认证解耦 — 已完成

- **认证边界**：`openGuard` 只认 `EzHarnessOpenToken`；有效的会话头、cookie
  也一律 401，OpenAPI 不触发任何登录流程。控制器拆出 `openapi.go`，
  令牌管理与审计仍留在会话面给用户安全页。
- **全显式**：删除 `EZHARNESS_OPENAPI_TOKEN` 注入；令牌由 agent 工具或安全页
  生成后显式传入，core 不注入环境变量、不读登录态。
- **界面改走会话面**：MCP 调用/OAuth 与多媒体生成/任务从 `/api/open/*`
  改到 `/api/mcp/*`、`/api/media/*`；open 面继续服务 SDK/外部程序，
  SDK 请求 `credentials: omit`。
- **agent 侧隔离**：system `<local_api>` 与内置技能只讲 OpenAPI
  （`create_openapi_token`、显式请求头），不再出现 `EzHarnessToken`、
  `auth.json`、`/api/auth`；systemprompt 测试新增泄漏断言。
- **MCP OAuth**：`401 + needs_auth` 按授权流程处理，不与 OpenAPI 令牌失效混用。
- **技能归位**：open-api 统一承载认证写法、各端点/数据结构、MCP OAuth 流程与 SDK；
  quick-app 只保留应用协议与构建，不再重复令牌/调用细节。

验证：core 全量测试与 vet 全绿；临时端口冒烟 open 面带会话头/cookie 均 401、
带 OpenAPI 令牌 200，会话面 `/api/media/jobs`、`/api/mcp/call` 正常；进程
env 无 `EZHARNESS_OPENAPI_TOKEN`；前端 build ✓；headless 安全页正常显示
OpenAPI 令牌与登录会话、无控制台错误 ✓。

## 修复 · dev.sh 的 core 生命周期 — 已完成

- **原因**：core 由桌面壳 detached 拉起（三端退出都不杀，设计如此），dev.sh
  也不管理它。旧 core 占着 5260 时端口选择递增到 5261，但桌面壳会按旧
  `server.json` 附着 5260 的旧实例，导致重新构建的 core/前端根本不生效。
- **改法**：dev.sh 构建后先 `ezharness stop`（`EZHARNESS_ROOT=release/dev`，
  只动 dev 根），再做端口选择并写配置；`trap ... EXIT` 在脚本退出（含
  Ctrl+C、关闭终端）时停掉 core。`--no-build` 也因此成为真正的快速重启。
- **未改**：桌面壳仍按“core 常驻”设计 detached 启动，正式使用退出 GUI 不杀 core。

验证：用假 npm 拉起 core 后退出，dev.sh 的 EXIT trap 停掉 core 并移除
`server.json`；`bash -n` ✓；重启后默认密码登录 200 ✓。

## Phase 13 · 设置页 core 进程管理 — 已完成

- **状态**：设置页新增「core 运行状态」：版本、监听地址、PID、当前代、运行时长；
  页面加载失败显示「未连接」，不再误报运行中。
- **桌面端启停**：桌面壳新增 `ez:core-stop/start/restart` IPC——按 server.json
  停进程（Windows 用 `taskkill /T`），健康探活确认退出后可按原端口重新拉起；
  重启后页面自动刷新，换的二进制立即生效。停止时先把 `coreProc` 置空，旧进程的
  退出按句柄比对忽略，不会误判成崩溃把桌面壳带走。
- **网页端边界**：网页没有拉起进程的能力，只展示状态；「重启服务」走原有
  换代接口，进程级启停提示改用桌面端/CLI。停止后跨页重挂载显示「未连接」，
  桌面端可「重新连接」。
- **接口**：`AppConfigView` 增加 `version/pid/startedAt`；`spawnCore` 健康轮询
  前重读 server.json，避免上一轮残留端口把新进程探活探错。

验证：core 全量测试、vet、前端 build ✓；headless Chrome 网页端设置页正常；
Electron CDP 实测停止 → 重挂载「未连接」→ 重新连接 → 重启（PID 93487→93827）
均成功，页面自动刷新 ✓。

## 2.0.2 九项修复 — 已完成

1. **DONE** macOS 安装包命名与 Windows/Linux 不一致（缺 desktop）
   - 当前行为：GitHub Actions 出的 mac dmg 名为 `ezharness-<版本>.dmg`，另两平台是 `ezharness-desktop-v<版本>-setup.exe` / `ezharness-desktop-v<版本>.AppImage`。
   - 预期：三平台安装包统一带 `desktop`。
   - 解决方案：`desktop/electron-builder.yml` 增加 `dmg.artifactName: ezharness-desktop-v${version}.dmg`，三平台统一为 `ezharness-desktop-v*` 命名。
2. **DONE** tui 启动落在旧会话
   - 当前行为：`ezharness` 直接进入当前活动分支，看到上次聊天记录。
   - 预期：启动即新会话（空分支）。
   - 解决方案：`cmdTUI` 启动时检查活动分支：已有消息且未在跑轮就新建分支并重取 bootstrap；已是空分支或正在跑轮则沿用（打开 tui 可能是为了看运行中的轮）。
3. **DONE** Windows 开机自启动拉起的是 tui 不是 desktop
   - 当前行为：登录项指向旧版 `ezharness.exe`；2.0 起该文件名是 CLI，无参启动进 TUI。
   - 预期：开机自启动拉起桌面端 `ezharness-desktop.exe`。
   - 解决方案：win 登录项显式写 `path: process.execPath`；桌面启动时 `repairAutoLaunch()` 把已启用的登录项按当前 `ezharness-desktop.exe` 重写，并扫描登录项清单，把仍指向旧 `ezharness.exe`（现为 CLI）的用户级项迁移到桌面端。
4. **DONE** tui 执行中发消息，同一条用户消息显示两遍
   - 当前行为：运行中发送会打断旧轮，旧轮 `turn_end` 清掉本地回显标记，新轮 `loop_start` 再补一条用户行。
   - 预期：只显示一条。
   - 解决方案：打断旧轮的 `turn_end` 不再清 `echoUser`，保留给紧随其后的新轮 `loop_start` 匹配；新增 `TestInterruptKeepsEcho` 覆盖。
5. **DONE** desktop 运行中提示两处重复且导致布局跳动
   - 当前行为：时间线左下角「xxx 执行中 · 第 N 轮」与输入框上方「xxx 执行中…（点击 ⏹ 终止）」并存；输入框上方的提示随工具出现/消失，布局跟着变。
   - 预期：只保留一处；运行期间始终显示「执行中 · 第 N 轮」，只换正在做的事的描述；运行提示里不出现终止文案。
   - 解决方案：删掉输入框上方的重复运行提示；时间线运行行改为整轮 `store.busy` 期间常驻，统一「执行中 · 第 N 轮 · 正在…」，只换描述，运行提示里不再带终止文案；输入区高度不再随工具起落变化。
6. **DONE** tui Windows 滚轮不滚动；Shift+Tab 切错档位
   - 当前行为：未开鼠标捕获，Windows 下滚轮无响应；Shift+Tab 循环思考强度。
   - 预期：滚轮滚动会话；Shift+Tab 循环审批力度。
   - 解决方案：开启 `tea.WithMouseCellMotion()` 并处理滚轮事件（±3 行）；Shift+Tab 改为 `cycleApprove` 循环「跟随安全 / 无审批 / 全审批」，`/permissions` 复用同一档位表；帮助文案同步。
7. **DONE** 多个页面未满宽、卡片无限向下拉伸（尤其多媒体页）
   - 当前行为：`.page > *` 全局限宽 624px，Tools/回调 1080，多媒体配置 980；多媒体左右两卡按内容高度，底部不齐。
   - 预期：页面内容满宽；多媒体左右卡片等高、底部对齐、卡片拉高。
   - 解决方案：`app.css` 去掉 `.page > *` 的 624px 限宽；删除 Tools/回调 1080 与多媒体配置 980 的页级上限；多媒体页改满高 flex 布局，左右卡片 `align-items: stretch` 等高、底边对齐，任务列表内部滚动，空态垂直居中；窄屏退回单列自然高度。
8. **DONE** supper_url 文件夹卡无名、未垂直居中、点击走系统资源管理器
   - 当前行为：尾斜杠目录 `fileBaseName` 为空；`fcard` 为 `vertical-align: top`；点击目录交给系统打开。
   - 预期：文件夹显示目录名；卡片与文本垂直居中；优先在右侧资源抽屉打开。
   - 解决方案：目录路径先去尾斜杠取名并直接渲染文件夹卡；`fcard` 改 `vertical-align: middle`；meta 确认为目录时补 `data-ftype="dir"`；点击走新增的 `store.openDirAt`——打开右侧资源抽屉并让目录树切到该目录（弹出窗口经 `dir` 信号转发）。
9. **DONE** 浏览器 screenshot 经常 30s 超时，重试又很快
   - 当前行为：core 侧默认 30s 桥超时与 desktop 内部等待/首帧护栏（waitIdle 10s + 截图 20s + 重试）叠加，内部还没收口就被 core 判超时；未上屏首帧慢时首截必挂。
   - 预期：截图稳定，失败时给出明确原因而不是笼统 30s 超时；重试快。
   - 解决方案：core 截图桥超时改为「等待上限 + 30s」余量，不再与桌面端内部 10s+20s 的等待/护栏叠加后抢先报 30s；desktop 改为「先挂上屏再等加载」——等待期间视图持续合成首帧，不再等完才挂、挂上立刻截；单次截图护栏 20s→8s，兜底 `capturePage` 加 4s 护栏，未上屏首帧等待 120ms→300ms，标签关背景节流（`setBackgroundThrottling(false)`）；失败信息带「打开浏览器抽屉或切到该标签后再试」。
