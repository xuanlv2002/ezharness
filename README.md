<div align="center">

<img src="docs/assets/avatar.webp" width="120" alt="ezharness">

# ezharness

**一个完全开源、免费的 Local-First Harness：可以持续沉淀你自己的工具链。**

[![Release](https://img.shields.io/github/v/release/xuanlv2002/ezharness?logo=github)](https://github.com/xuanlv2002/ezharness/releases)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)](https://github.com/xuanlv2002/ezharness/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-online-38bdf8?logo=readthedocs)](https://xuanlv2002.github.io/ezharness/)

**简体中文** · [English](README.en.md)

</div>

https://github.com/user-attachments/assets/ab50b581-1844-48cb-ba0c-e5cacba3ab88

<p align="center"><sub>80 秒演示 · <a href="docs/assets/demo.mp4">下载 1080p</a></sub></p>

<p align="center">
  <img src="docs/assets/diagrams/architecture-lite.svg" alt="架构">
</p>

## 它能做什么

**全方位支持：电脑终端、Web 浏览器、本机电脑应用。** 命令行的活在共享终端里干，网页在共享浏览器里操作，桌面上的真实应用用电脑操作（computer use）——三种动手方式都在同一个会话里，人随时能看见、能接管。

<br>

<img src="docs/assets/协同-终端.gif" width="46%" align="right" alt="共享终端">

**终端**

每个标签一个真实 PTY。它在这条 shell 里执行命令，你也可以直接敲，两边看到的是同一个终端。

长任务不用等：命令一发出就返回任务 id，你看着进度，它去做别的，回头取结果。输出经过整理再进模型——去掉了命令回显和提示符、几百行重复警告折叠成一行、错误行单独拗出来带行号，日志烂掉它也能一眼看出病因。

<br clear="right">

<img src="docs/assets/协同-浏览器.gif" width="46%" align="right" alt="共享浏览器">

**浏览器**

内嵌 Chromium。它操作页面时界面锁定并同步给你看，操作间隙你可以随时接管鼠标。

核样式、找元素它优先用 `eval` 读计算值，不靠反复截图猜；必须截图时只截你关心的那个元素，自动放大到看得清。

<br clear="right">

**电脑应用（computer use）**

本机桌面上的真实应用窗口。经授权后它可以截图看窗口、点击、拖拽、滚动、输入文字和组合键——先看清再动手，操作完再截一张确认结果。

权限走「电脑操作」页的 `computer` 规则：操作前先弹「接管电脑」确认卡，同意后进入接管态——屏幕显示接管提示，只读动作放行，名单内应用（默认记事本、画图）直接执行，名单外的应用再弹应用授权卡（仅本会话 / 加入白名单并同意 / 拒绝）。操作期间按 Esc（或 AI 自己 `cancel`）退出接管，本轮继续；同一个应用在本会话内同意一次后下次免卡，新开分支不继承。

<br clear="right">

<img src="docs/assets/快应用.gif" width="46%" align="right" alt="快应用">

**快应用**

让它给你做一个小工具，保存成一个目录。以后钉在侧栏点开就用，不用重讲一遍需求。它自己也能读文档调用这个应用。

<br clear="right">

<img src="docs/assets/pinboard.png" width="46%" align="right" alt="便签板">

**便签**

一个小设计：随手记下当天在干什么，按天归档。可以贴图、挂截止时间、关联到某个会话，桌面端能单独开一个小窗。用着顺手就好，不算什么大功能。

<br clear="right">

<img src="docs/assets/media-workbench.png" width="46%" align="right" alt="多媒体工作台">

**多媒体**

图片、语音、视频生成走同一个任务队列，带每日配额。

<br clear="right">

<img src="docs/assets/image-annotate.gif" width="46%" align="right" alt="资源页图片画板圈注">

**文件**

读写本地文件，编辑文本、Markdown、HTML 并做 Git 对比；Word / PDF / Excel / PPT 在线预览；图片可以画板圈注后回填给它。

<br clear="right">

<img src="docs/assets/callbacks.png" width="46%" align="right" alt="定时回调">

**定时回调**

给它定个点：只跑一次、隔一段跑、或按 cron 表跑。到点可以干三种事：

- **给会话发一条消息** — 就像你在那个时候说了一句话，agent 接着干，干完回来汇报
- **调一个快应用端点** — 直接跑你写好的后端，不经过模型
- **执行一段脚本** — 在工作目录里起一个 shell，拿到退出码和输出尾巴

这三种都会写运行记录，成功失败都能在页面上看到。

<br clear="right">

core 在托盘常驻，关窗口不停；有结果会弹通知。

<img src="docs/assets/frontend.png" width="46%" align="right" alt="三端入口">

**三端入口**

一个 core 常驻，桌面端、浏览器页面、CLI 共用同一份前端。

<br clear="right">

## 数据放在哪

无需账号登陆，模型按需求配置：智谱 GLM / DeepSeek / 硅基流动，或任意 OpenAI/Anthropic 兼容接口。

```
data/
├── sessions/<id>/        trace.jsonl · session.json · prefs.json
├── memory/               longterm/ · skills/ · pending-ops.json
├── apps/<app-id>/        快应用
├── media/                生成的图/音/视频
├── workspace/            agent 的工作目录
├── callbacks.json        定时回调
├── models.json           语言模型
├── mcp.json              MCP 服务器
├── topics.json           会话树索引
└── pinboard.json         便签板
```

安装版在 `%APPDATA%\ezharness\data`（macOS `~/Library/Application Support/ezharness/data`，Linux `~/.config/ezharness/data`），升级不丢。设置页「格式化」清空并恢复首次运行状态。

## 快速开始

**1. 装** — [Releases](https://github.com/xuanlv2002/ezharness/releases) 下载，一个包含桌面端 + CLI + core。

| 平台 | 文件 |
| --- | --- |
| Windows | `ezharness-desktop-v<版本>-setup.exe`（写入 PATH） |
| macOS / Linux | `.dmg` / `.AppImage` |

Mac 由于安全问题， 安装完成之后需要做设置内允许启动
<img width="793" height="384" alt="截屏2026-12-03 21 58 16" src="https://github.com/user-attachments/assets/0dab4def-59bc-44cd-8225-d32353489704" />

dmg 没有安装脚本，CLI 不会自动进 PATH；要在终端直接敲 `ezharness`，把包里的 CLI（`ezharness.app/Contents/ezharness.exe`）链一下：

```sh
sudo ln -sfn /Applications/ezharness.app/Contents/ezharness.exe /usr/local/bin/ezharness
```

ad-hoc 签名，被系统拦下属正常：SmartScreen 点「更多信息 → 仍要运行」，macOS 右键「打开」；CLI 在终端被拦就 `xattr -dr com.apple.quarantine /Applications/ezharness.app`。

**2. 配模型** — 打开桌面端，左侧「模型」选预设或手填 apiKey，点亮默认。 这里非常推荐使用便宜且快速的deepseek-flash。

**3. 用** — 回到对话直接说。审批卡和工具卡出现在时间线里；它跑的命令在右侧「终端」页，它开的网页在「浏览器」页；要操作桌面应用时，名单外的应用会弹确认卡，同意后本会话免卡。

**4. CLI**

```sh
ezharness                      # TUI
ezharness chat "一句话问它"     # 单轮
ezharness stop                 # 停 core
ezharness server --detach      # 纯服务端，浏览器开 127.0.0.1:5260
```

## 一些工程设计思路

<details>
<summary><b>追加式上下文</b></summary>

会话档案 `trace.jsonl` 只增不改。到水位就地折叠成四节摘要，模型只看摘要 + 最近两轮；时间线渲染全量，整理卡是懒加载边界。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=上下文)

<img src="docs/assets/diagrams/context-lite.svg" alt="追加式上下文">

</details>

<details>
<summary><b>会话树</b></summary>

任意一条消息可以分叉成新线；长对话归档换代，切线不打断后台轮次。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=会话树)

<img src="docs/assets/diagrams/session-tree-lite.svg" alt="会话树">

</details>

<details>
<summary><b>快应用协议</b></summary>

一个目录就是一个应用：`app.quick` 声明端点，`APP.md` 告诉 agent 怎么调。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=快应用)

<img src="docs/assets/diagrams/quick-app-lite.svg" alt="快应用协议">

</details>

<details>
<summary><b>架构：一个 core，三种入口</b></summary>

一个常驻 core 装下全部能力，前端构建一次嵌进去；桌面端、浏览器、CLI 都是它的入口。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=架构)

</details>

<details>
<summary><b>完整功能表</b></summary>

| 模块 | 能做什么 |
| --- | --- |
| 对话 | 时间线、工具卡；审批 / 提问 / 计划确认卡就地决策；`task` 分身并行 |
| 共享终端 | 每标签一个真实 PTY，人和 agent 写同一个 shell |
| 共享浏览器 | 内嵌真实 Chromium；AI 操作时上锁，闲时直接接管 |
| 电脑操作 | computer use：截图 / 点击 / 输入 / 滚动本机应用；安全页应用白名单/黑名单，名单外应用弹确认卡、同意后本会话免卡 |
| 资源页 | 文本 / Markdown / HTML 编辑保存、Git 对比；Word / PDF / Excel / PPT 预览；图片画板圈注回填 |
| 便签 | 自由摆放的便签板：截止时间、贴图、关联会话、按天归档；桌面端独立小窗 |
| 定时回调 | `once` / `interval` / `cron`：给会话发消息、触发快应用端点、跑脚本 |
| 多媒体 | 图片 / 语音 / 视频生成，统一任务流与每日配额 |
| 记忆 | `memory` 工具提案，你确认后写入 user / soul / 项目记忆 |
| 技能 | 内建 8 个，自建放 `memory/skills/`；清单常驻，正文按需 |
| MCP | http / sse / stdio，OAuth；模型侧只有一个 `mcp_router` |
| 安全 | 四档审批、命令与路径白名单、OpenAPI 令牌与审计 |
| 桌面 | 托盘、悬浮球 / 桌面宠物、通知窗、便签窗 |

</details>

## 文档

[在线文档](https://xuanlv2002.github.io/ezharness/)：[架构](https://xuanlv2002.github.io/ezharness/#doc=架构) · [上下文](https://xuanlv2002.github.io/ezharness/#doc=上下文) · [会话树](https://xuanlv2002.github.io/ezharness/#doc=会话树) · [快应用](https://xuanlv2002.github.io/ezharness/#doc=快应用) · [技能](https://xuanlv2002.github.io/ezharness/#doc=技能) · [记忆](https://xuanlv2002.github.io/ezharness/#doc=记忆) · [定时回调](https://xuanlv2002.github.io/ezharness/#doc=定时回调) · [共享工作区](https://xuanlv2002.github.io/ezharness/#doc=共享工作区) · [多媒体](https://xuanlv2002.github.io/ezharness/#doc=多媒体) · [MCP](https://xuanlv2002.github.io/ezharness/#doc=MCP) · [模型](https://xuanlv2002.github.io/ezharness/#doc=模型) · [工具速查](https://xuanlv2002.github.io/ezharness/#doc=工具速查) · [认证与 OpenAPI](https://xuanlv2002.github.io/ezharness/#doc=认证与OpenAPI) · [计划](https://xuanlv2002.github.io/ezharness/#doc=计划) · [电脑操作](https://xuanlv2002.github.io/ezharness/#doc=电脑操作)

agent 引擎来自 [ezloop](https://github.com/xuanlv2002/ezloop)。

## 从源码构建

前置 [Go 1.26+](https://go.dev/dl/)、[Node.js](https://nodejs.org/)。`script\dev.bat` 调试（macOS / Linux 用 `script/dev.sh`），`script\build.bat` 打包到 `release\v<版本>\`。

## 许可

[Apache-2.0](LICENSE)
