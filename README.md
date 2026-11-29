<div align="center">

<img src="docs/assets/avatar.webp" width="120" alt="ezharness">

# ezharness

**把 AI 放进电脑，而不是关在浏览器里。**

翻文件、跑终端、开网页、做图配音剪视频；不断沉淀为你的专用工作台。

[![Release](https://img.shields.io/github/v/release/xuanlv2002/ezharness?logo=github)](https://github.com/xuanlv2002/ezharness/releases)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)](https://github.com/xuanlv2002/ezharness/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-online-38bdf8?logo=readthedocs)](https://xuanlv2002.github.io/ezharness/)
[![Go Version](https://img.shields.io/badge/go-1.26%2B-00ADD8?logo=go)](https://go.dev)
[![Frontend](https://img.shields.io/badge/frontend-Svelte%205-ff3e00?logo=svelte)](https://svelte.dev)
[![Desktop](https://img.shields.io/badge/desktop-Electron-47848f?logo=electron)](https://www.electronjs.org/)

**简体中文** · [English](README.en.md)

</div>

<p align="center">
  <img src="docs/assets/demo.gif" alt="ezharness" width="860">
</p>

ezharness 是一个桌面 Agent 工作台。它直接在真实的终端、浏览器和文件上干活；做的小工具、学到的流程、记下的偏好会留下来，下次接着用。

## 特点

| | |
| --- | --- |
| **同一份环境** | 同一个 shell、同一个原生网页；AI 操作时可见，忙时上锁，闲时可直接接管 |
| **产出留得下** | 流程先写成技能，跑顺后固化成快应用；偏好进记忆，常做的事变定时任务 |
| **会话是一棵树** | 任意消息分叉，长对话归档换代，分支在后台继续跑 |
| **本机、单实例、自选模型** | 一个安装包三个入口，core 常驻；文件密钥数据在本机，模型接哪家都行 |

## 几个例子

- **收拾电脑**：「把下载文件夹按项目归好类，重名自动编号。」它去翻目录、建文件夹、改文件名。
- **修 Bug**：在项目里读代码、跑测试，出错就接着修。
- **查资料**：「把这几家网站的价格抄成表格。」它开网页、翻页、读表。
- **做设计**：截图圈出要改的地方，发回去；它接着改。
- **做素材**：海报、配音、短视频，在同一个工作台里排队生成。
- **做小工具**：「做个番茄钟。」生成后点开就用，钉在侧栏，下次直接叫。
- **定时干活**：每天早上九点发日报，每小时同步一次数据，或者跑个备份脚本。
- **搭自动化**：把跑顺的流程固化成快应用，交给代码执行，不再每轮让模型重跑。

## 界面

<p align="center">
  <img src="docs/assets/workspace-drawer.png" width="32%" alt="共享终端">
  <img src="docs/assets/browser-lock.png" width="32%" alt="共享浏览器">
  <img src="docs/assets/workbench-accumulated.png" width="32%" alt="快应用与积累">
</p>
<p align="center"><sub>共享终端 · 共享浏览器 · 快应用与积累</sub></p>

<p align="center">
  <img src="docs/assets/media-workbench.png" width="49%" alt="多媒体工作台">
  <img src="docs/assets/image-annotate.gif" width="49%" alt="图片画板标注">
</p>
<p align="center"><sub>多媒体工作台 · 图片画板标注</sub></p>

## 越用越顺手

| 留下的东西 | 变成什么 |
| --- | --- |
| 讲清一次的流程 | 技能，下次它自己读，不用再说一遍 |
| 跑顺的流程 | 固化成快应用，钉在侧栏或交给代码执行 |
| 确认过的偏好 | 长期记忆，项目和习惯不用反复交代 |
| 常做的事 | 定时任务，到点自己跑 |

台面会越用越厚。

## 快速开始

从 [Releases](https://github.com/xuanlv2002/ezharness/releases) 下载：

- **Windows**：`ezharness-desktop-v<版本>-setup.exe`，一次装好桌面端、CLI 和 core；默认写入系统 PATH。配置和数据在 `%APPDATA%\ezharness`，升级不丢。
- **macOS / Linux**：`.dmg` / `.AppImage` 里带齐三件套。
- **纯服务端**：跑 `ezharness-core.exe`（或 `ezharness server --detach`），浏览器打开 `http://127.0.0.1:<端口>`。

三端用默认密码 `ezharness` 隐式登录，不弹登录页。OpenAPI 没有默认令牌，AI 需要时自己生成。

1. 打开「模型」页填 apiKey，点亮新会话默认模型；要生成图片/语音/视频，再到「多媒体 · 模型与限额」配置。
2. 回对话，把任务交给它。输入框上方可切换本会话的模型、思考强度、审批档位。
3. 它需要人时（审批、提问、计划确认），决策卡出现在时间线里，顶栏也会提醒。

每个平台附 `SHA256SUMS`；产物为 ad-hoc 签名，被系统拦截时（SmartScreen「更多信息 → 仍要运行」；macOS 右键「打开」）属正常现象。

## 它由什么组成

三个 exe，一个常驻 core。CLI 和桌面端都是 core 的入口，退出都不碰 core。

```mermaid
flowchart TB
    CLI["ezharness.exe · CLI / TUI"]
    DESK["ezharness-desktop.exe · Electron 壳"]
    WEB["浏览器（web 端形态）"]
    CORE["ezharness-core.exe · Go + gin · 常驻单实例<br/>REST / SSE / WS · agent 引擎 · 内嵌页面"]
    HE["无头浏览器<br/>chromedp → 本机 Chrome/Edge"]
    CLI -- "ensureCore：附着或拉起" --> CORE
    DESK -- "ensureCore：附着或拉起" --> CORE
    WEB -- "默认密码隐式登录" --> CORE
    CORE -. "浏览器桥（桌面端在场时优先）" .-> DESK
    CORE -. "桥未连接时兜底" .-> HE
```

接口鉴权用 `EzHarnessToken`；脚本和快应用走 `/api/open/*`，用 `EzHarnessOpenToken`。详见[三分架构](docs/md/三分架构.md)。agent 引擎来自姊妹仓库 [ezloop](https://github.com/xuanlv2002/ezloop)。

## 文档

[在线文档](https://xuanlv2002.github.io/ezharness/)（中英文切换）

[三分架构](docs/md/三分架构.md) · [模型配置](docs/md/模型配置.md) · [多媒体](docs/md/多媒体.md) · [session](docs/md/session设计.md) · [上下文](docs/md/上下文设计.md) · [协同](docs/md/协同设计.md) · [快应用](docs/md/快应用.md) · [定时回调](docs/md/定时回调.md) · [工具快查](docs/md/external.md) · [认证与 OpenAPI](docs/md/认证与openapi.md) · [skill](docs/md/skill设计.md) · [MCP](docs/md/mcp设计.md) · [计划](docs/md/plan设计.md) · [设计理念](docs/md/设计理念.md)

## 从源码构建

前置：[Go 1.26+](https://go.dev/dl/)、[Node.js](https://nodejs.org/)。版本单源为 `script/version.yaml`：

```sh
script\dev.bat      # 调试：前端构建 + core/cli 编译，前台启动 Electron
script\build.bat    # 发布打包 -> release\v<版本>\

script/dev.sh       # macOS / Linux 同 dev.bat
```

需要修改 [ezloop](https://github.com/xuanlv2002/ezloop) 时，在 `core/go.mod` 用 `replace` 指向本地仓库。

## 许可

[Apache-2.0](LICENSE)

---

<div align="center">

**ezharness** — 自己用着顺手，就分享给你。

</div>
