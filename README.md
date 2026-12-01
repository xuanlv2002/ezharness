<div align="center">

<img src="docs/assets/avatar.webp" width="120" alt="ezharness">

# ezharness

**一个不断沉淀个人资产的桌面端个人助手。**

[![Release](https://img.shields.io/github/v/release/xuanlv2002/ezharness?logo=github)](https://github.com/xuanlv2002/ezharness/releases)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)](https://github.com/xuanlv2002/ezharness/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-online-38bdf8?logo=readthedocs)](https://xuanlv2002.github.io/ezharness/)

**简体中文** · [English](README.en.md)

</div>

https://github.com/user-attachments/assets/ab50b581-1844-48cb-ba0c-e5cacba3ab88

<p align="center"><sub>80 秒演示 · <a href="docs/assets/demo.mp4">下载 1080p</a></sub></p>

在你的电脑上跑 agent：真实的终端、浏览器、文件。做出来的东西不随对话消失——小工具变快应用，流程变技能，偏好变记忆，常做的事变定时任务。

## 特点

### 追加式上下文

<img src="docs/assets/diagrams/context-lite.svg" alt="追加式上下文">

会话档案 `trace.jsonl` 只增不改。到水位就地折叠成四节摘要，模型只看摘要 + 最近两轮；时间线渲染全量，整理卡是懒加载边界。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=上下文)

### 快应用协议

<img src="docs/assets/diagrams/quick-app-lite.svg" alt="快应用协议">

一个目录就是一个应用：`app.quick` 声明，`APP.md` 告诉 agent 怎么调。人钉侧栏，agent 读文档调用，接口形态由应用自己定。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=快应用)

### 树状分支

<img src="docs/assets/diagrams/session-tree-lite.svg" alt="会话树">

任意一条消息分叉成新线，长对话归档换代；切线不打断后台轮次。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=会话树)

### 前后端分离

<img src="docs/assets/diagrams/architecture-lite.svg" alt="架构">

一个常驻 core 装下全部能力，前端构建一次嵌进去；桌面端、浏览器、CLI 都是它的入口。→ [详情](https://xuanlv2002.github.io/ezharness/#doc=架构)

<p align="center">
  <img src="docs/assets/frontend.png" alt="桌面端、浏览器、CLI 同框" width="72%">
</p>
<p align="center"><sub>桌面端 · 浏览器 · TUI 同框：同一份页面，三个入口</sub></p>

<details>
<summary><b>功能一览</b></summary>

| 模块 | 能做什么 |
| --- | --- |
| 对话 | 时间线、工具卡；审批 / 提问 / 计划确认卡就地决策；`task` 分身并行 |
| 共享终端 | 每标签一个真实 PTY，人和 agent 写同一个 shell |
| 共享浏览器 | 内嵌真实 Chromium；AI 操作时上锁，闲时直接接管 |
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

## 沉淀

| 你做的事 | 留下的东西 | 下一轮 system 里 |
| --- | --- | --- |
| 说出偏好、项目约束 | 记忆条目（提案 → 你确认） | `<memory>` |
| 讲清一套流程 | `SKILL.md` | `<skills>` |
| 让它做个工具 | `apps/<id>/` 快应用 | `<apps>` |
| 定一件常做的事 | `callbacks.json` 任务 | `<callbacks>` |

## 界面

<p align="center">
  <img src="docs/assets/overview.png" alt="ezharness 主界面" width="92%">
</p>



<p align="center">
  <img src="docs/assets/workspace-drawer.png" width="32%" alt="共享终端">
  <img src="docs/assets/browser-lock.png" width="32%" alt="共享浏览器">
  <img src="docs/assets/workbench-accumulated.png" width="32%" alt="快应用">
</p>

<p align="center">
  <img src="docs/assets/pinboard.png" width="32%" alt="便签板">
  <img src="docs/assets/media-workbench.png" width="32%" alt="多媒体工作台">
  <img src="docs/assets/image-annotate.gif" width="32%" alt="资源页图片画板圈注">
</p>


## 快速开始

**1. 安装** — 从 [Releases](https://github.com/xuanlv2002/ezharness/releases) 下载，一个包装齐桌面端 + CLI + core：

| 平台 | 文件 |
| --- | --- |
| Windows | `ezharness-desktop-v<版本>-setup.exe`（写入 PATH） |
| macOS / Linux | `.dmg` / `.AppImage` |

ad-hoc 签名，被系统拦下属正常：SmartScreen 点「更多信息 → 仍要运行」，macOS 右键「打开」。

**2. 启动** — 打开桌面端，它在后台拉起 core（常驻、只监听 `127.0.0.1:5260`），默认密码静默登录，没有登录页。关掉窗口不停 core。

**3. 配模型** — 左侧「模型」选预设（智谱 GLM / DeepSeek / 硅基流动）或手填，填 apiKey，点亮默认。要生成图 / 音 / 视频再去「多媒体」配。

**4. 开始用** — 回到对话直接说。工具卡、审批卡出现在时间线里；AI 跑的命令在右侧「终端」页可见，它开的网页在「浏览器」页。

**5. CLI**

```sh
ezharness                      # TUI
ezharness chat "一句话问它"     # 单轮
ezharness stop                 # 停 core
ezharness server --detach      # 纯服务端，浏览器开 127.0.0.1:5260
```

<details>
<summary><b>数据在哪</b></summary>

安装版在 `%APPDATA%\ezharness\data`（macOS `~/Library/Application Support/ezharness/data`，Linux `~/.config/ezharness/data`），升级不丢。

```
data/
├── sessions/<id>/        会话档案：trace.jsonl · session.json · prefs.json
├── memory/               longterm/{user,soul,projects}.json · skills/ · pending-ops.json
├── apps/<app-id>/        快应用
├── workspace/            agent 工作目录
├── callbacks.json        定时回调
├── models.json           语言模型
├── mcp.json              MCP 服务器
├── topics.json           会话树索引
└── pinboard.json         便签板
```

设置页「格式化」清空全部并恢复首次运行状态。

</details>

## 文档

[在线文档](https://xuanlv2002.github.io/ezharness/)：[架构](https://xuanlv2002.github.io/ezharness/#doc=架构) · [上下文](https://xuanlv2002.github.io/ezharness/#doc=上下文) · [会话树](https://xuanlv2002.github.io/ezharness/#doc=会话树) · [快应用](https://xuanlv2002.github.io/ezharness/#doc=快应用) · [技能](https://xuanlv2002.github.io/ezharness/#doc=技能) · [记忆](https://xuanlv2002.github.io/ezharness/#doc=记忆) · [定时回调](https://xuanlv2002.github.io/ezharness/#doc=定时回调) · [共享工作区](https://xuanlv2002.github.io/ezharness/#doc=共享工作区) · [多媒体](https://xuanlv2002.github.io/ezharness/#doc=多媒体) · [MCP](https://xuanlv2002.github.io/ezharness/#doc=MCP) · [模型](https://xuanlv2002.github.io/ezharness/#doc=模型) · [工具速查](https://xuanlv2002.github.io/ezharness/#doc=工具速查) · [认证与 OpenAPI](https://xuanlv2002.github.io/ezharness/#doc=认证与OpenAPI) · [计划](https://xuanlv2002.github.io/ezharness/#doc=计划)

agent 引擎来自 [ezloop](https://github.com/xuanlv2002/ezloop)。

## 从源码构建

前置 [Go 1.26+](https://go.dev/dl/)、[Node.js](https://nodejs.org/)。`script\dev.bat` 调试（macOS / Linux 用 `script/dev.sh`），`script\build.bat` 打包到 `release\v<版本>\`。

## 许可

[Apache-2.0](LICENSE)
