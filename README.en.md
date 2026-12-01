<div align="center">

<img src="docs/assets/avatar.webp" width="120" alt="ezharness">

# ezharness

**A desktop assistant that keeps accumulating your personal assets.**

[![Release](https://img.shields.io/github/v/release/xuanlv2002/ezharness?logo=github)](https://github.com/xuanlv2002/ezharness/releases)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)](https://github.com/xuanlv2002/ezharness/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-online-38bdf8?logo=readthedocs)](https://xuanlv2002.github.io/ezharness/)

[简体中文](README.md) · **English**

</div>

<p align="center">
  <img src="docs/assets/demo.gif" alt="ezharness" width="860">
</p>
<p align="center">
  ▶ <b><a href="docs/assets/demo.mp4">80-second demo video</a></b> (1080p, 14 MB) · <a href="https://xuanlv2002.github.io/ezharness/#video">play online</a>
</p>

Runs an agent on your computer with a real terminal, browser and files. What it builds outlives the conversation — tools become quick apps, processes become skills, preferences become memory, chores become scheduled jobs.

## Highlights

### Append-only context

<img src="docs/assets/diagrams/context-lite.svg" alt="Append-only context">

The session archive `trace.jsonl` is append-only. At the water mark it folds in place into a four-part summary; the model sees the summary plus the last two turns, the timeline renders everything with trim cards as lazy-load boundaries. → [Details](https://xuanlv2002.github.io/ezharness/#doc=上下文)

### Quick app protocol

<img src="docs/assets/diagrams/quick-app-lite.svg" alt="Quick app protocol">

One directory is one app: `app.quick` declares it, `APP.md` tells the agent how to call it. People pin it to the sidebar, the agent reads the doc and calls it; the interface shape is the app's call. → [Details](https://xuanlv2002.github.io/ezharness/#doc=快应用)

### Session tree

<img src="docs/assets/diagrams/session-tree-lite.svg" alt="Session tree">

Fork any message into a new line, archive long conversations into the next generation; switching lines never cancels a running turn. → [Details](https://xuanlv2002.github.io/ezharness/#doc=会话树)

### Front / back separation

<img src="docs/assets/diagrams/architecture-lite.svg" alt="Architecture">

One resident core holds every capability with the frontend embedded once; desktop app, browser and CLI are all just entry points. → [Details](https://xuanlv2002.github.io/ezharness/#doc=架构)

<p align="center">
  <img src="docs/assets/frontend.png" alt="Desktop, browser and TUI side by side" width="72%">
</p>
<p align="center"><sub>Desktop · browser · TUI side by side: one page, three entry points</sub></p>

<details>
<summary><b>Everything else</b></summary>

| Module | What it does |
| --- | --- |
| Chat | Timeline with tool cards; approval / question / plan-review cards decided in place; parallel `task` forks |
| Shared terminal | One real PTY per tab; you and the agent write to the same shell |
| Shared browser | Embedded real Chromium; locked while the agent works, yours to click when idle |
| Resources | Edit and save text / Markdown / HTML, diff against Git; Word / PDF / Excel / PPT preview; annotate images and send back |
| Pinboard | Free-form sticky notes with due dates, pictures and linked sessions, archived by day; a dedicated desktop window |
| Scheduled callbacks | `once` / `interval` / `cron`: message a session, hit a quick-app endpoint, run a script |
| Media | Image / speech / video generation with one job queue and a daily quota |
| Memory | The `memory` tool proposes, you confirm, it lands in user / soul / project memory |
| Skills | 8 built in, custom ones in `memory/skills/`; manifest resident, bodies on demand |
| MCP | http / sse / stdio with OAuth; the model sees a single `mcp_router` |
| Security | Four approval levels, command and path allowlists, OpenAPI tokens and audit |
| Desktop | Tray, floating ball / desktop pet, notification window, pin window |

</details>

## Accumulation

| What you do | What stays | In the next system prompt |
| --- | --- | --- |
| State a preference or project constraint | Memory entry (proposed → confirmed) | `<memory>` |
| Explain a process once | `SKILL.md` | `<skills>` |
| Ask it to build a tool | `apps/<id>/` quick app | `<apps>` |
| Set up a recurring chore | `callbacks.json` job | `<callbacks>` |

## Screenshots

<p align="center">
  <img src="docs/assets/overview.png" alt="ezharness main window" width="92%">
</p>

<p align="center">
  <img src="docs/assets/workspace-drawer.png" width="24%" alt="Shared terminal">
  <img src="docs/assets/browser-lock.png" width="24%" alt="Shared browser">
  <img src="docs/assets/workbench-accumulated.png" width="24%" alt="Quick apps">
  <img src="docs/assets/pinboard.png" width="24%" alt="Pinboard">
</p>

## Getting started

**1. Install** — download from [Releases](https://github.com/xuanlv2002/ezharness/releases); one package with desktop app + CLI + core:

| Platform | File |
| --- | --- |
| Windows | `ezharness-desktop-v<version>-setup.exe` (adds to PATH) |
| macOS / Linux | `.dmg` / `.AppImage` |

Ad-hoc signed; if the OS blocks it that is expected — SmartScreen → "More info → Run anyway", macOS right-click → Open.

**2. Launch** — open the desktop app. It spawns the core in the background (resident, bound to `127.0.0.1:5260` only); silent sign-in with the default password, no login page. Closing the window does not stop the core.

**3. Add a model** — **Models** in the sidebar: pick a preset (Zhipu GLM / DeepSeek / SiliconFlow) or fill in manually, add the apiKey, mark it default. For image / speech / video, configure those under **Media**.

**4. Use it** — go back to chat and just say it. Tool cards and approval cards appear in the timeline; commands the agent runs show on the **Terminal** tab, pages it opens on the **Browser** tab.

**5. CLI**

```sh
ezharness                      # TUI
ezharness chat "one question"  # single shot
ezharness stop                 # stop the core
ezharness server --detach      # headless; open 127.0.0.1:5260 in a browser
```

<details>
<summary><b>Where the data lives</b></summary>

Installed builds keep data in `%APPDATA%\ezharness\data` (macOS `~/Library/Application Support/ezharness/data`, Linux `~/.config/ezharness/data`); upgrades don't touch it.

```
data/
├── sessions/<id>/        session archive: trace.jsonl · session.json · prefs.json
├── memory/               longterm/{user,soul,projects}.json · skills/ · pending-ops.json
├── apps/<app-id>/        quick apps
├── workspace/            agent working directory
├── callbacks.json        scheduled callbacks
├── models.json           language models
├── mcp.json              MCP servers
├── topics.json           session tree index
└── pinboard.json         pinboard
```

"Format" on the Settings page wipes everything and restores first-run state.

</details>

## Documentation

The **[docs site](https://xuanlv2002.github.io/ezharness/)** (design notes in Chinese): [Architecture](https://xuanlv2002.github.io/ezharness/#doc=架构) · [Context](https://xuanlv2002.github.io/ezharness/#doc=上下文) · [Session tree](https://xuanlv2002.github.io/ezharness/#doc=会话树) · [Quick apps](https://xuanlv2002.github.io/ezharness/#doc=快应用) · [Skills](https://xuanlv2002.github.io/ezharness/#doc=技能) · [Memory](https://xuanlv2002.github.io/ezharness/#doc=记忆) · [Callbacks](https://xuanlv2002.github.io/ezharness/#doc=定时回调) · [Workspace](https://xuanlv2002.github.io/ezharness/#doc=共享工作区) · [Media](https://xuanlv2002.github.io/ezharness/#doc=多媒体) · [MCP](https://xuanlv2002.github.io/ezharness/#doc=MCP) · [Models](https://xuanlv2002.github.io/ezharness/#doc=模型) · [Tools](https://xuanlv2002.github.io/ezharness/#doc=工具速查) · [Auth & OpenAPI](https://xuanlv2002.github.io/ezharness/#doc=认证与OpenAPI) · [Plan](https://xuanlv2002.github.io/ezharness/#doc=计划)

The agent engine comes from [ezloop](https://github.com/xuanlv2002/ezloop).

## Building from source

Needs [Go 1.26+](https://go.dev/dl/) and [Node.js](https://nodejs.org/). `script\dev.bat` to debug (`script/dev.sh` on macOS / Linux), `script\build.bat` to package into `release\v<version>\`.

## License

[Apache-2.0](LICENSE)
