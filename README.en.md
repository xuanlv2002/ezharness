<div align="center">

<img src="docs/assets/avatar.webp" width="120" alt="ezharness">

# ezharness

**A completely free, local-first harness that keeps accumulating into your own toolchain.**

[![Release](https://img.shields.io/github/v/release/xuanlv2002/ezharness?logo=github)](https://github.com/xuanlv2002/ezharness/releases)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)](https://github.com/xuanlv2002/ezharness/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-online-38bdf8?logo=readthedocs)](https://xuanlv2002.github.io/ezharness/)

[简体中文](README.md) · **English**

</div>

https://github.com/user-attachments/assets/ab50b581-1844-48cb-ba0c-e5cacba3ab88

<p align="center"><sub>80-second demo · <a href="docs/assets/demo.mp4">download 1080p</a></sub></p>

<p align="center">
  <img src="docs/assets/diagrams/architecture-lite.svg" alt="Architecture">
</p>

## What it does

**Full coverage: the computer terminal, the web browser, and native desktop apps.** Command-line work happens in the shared terminal, web pages in the shared browser, and real desktop apps through computer use — all three in the same session, visible and interruptible by you at any time.

<br>

<img src="docs/assets/协同-终端.gif" width="46%" align="right" alt="Shared terminal">

**Terminal**

One real PTY per tab. The agent runs commands in this shell and you can type into it too — you both see the same terminal.

Long-running work doesn't block: the command returns a job id immediately, you watch the progress, it goes off to do something else and picks the result up later. Output is cleaned before it reaches the model — command echo and prompts stripped, hundreds of repeated warnings folded into one line, error lines pulled out with line numbers, so it can spot the cause even in a messy log.

<br clear="right">

<img src="docs/assets/协同-浏览器.gif" width="46%" align="right" alt="Shared browser">

**Browser**

An embedded Chromium. While the agent drives the page the UI locks and mirrors it to you; between actions you can take the mouse back.

For styles and element lookups it prefers `eval` with computed values over guessing from screenshots; when a screenshot is needed it captures just the element you care about, auto-zoomed until it's legible.

<br clear="right">

**Desktop apps (computer use)**

Real application windows on your machine. Once authorized, it can screenshot a window, click, drag, scroll, type text and send key combos — look before acting, then take another screenshot to confirm.

Permission follows the `computer` rule on the computer-use page: every session starts with a takeover confirmation card, and once you approve it the AI is in takeover — the screen shows a takeover indicator, read-only actions run directly, apps on the allowlist (Notepad, Paint by default) execute without further cards, and any other app raises an app authorization card (this session only / add to allowlist and approve / deny). Press Esc (or let the AI call `cancel`) to end takeover while the turn keeps running; approving an app once in a session skips the card for the same app, and new branches do not inherit it.

<br clear="right">

<img src="docs/assets/快应用.gif" width="46%" align="right" alt="Quick apps">

**Quick apps**

Ask it to build you a small tool and it gets saved as a directory. Pin it to the sidebar and it's one click away — no need to explain the request again. The agent can read the app's doc and call it on its own.

<br clear="right">

<img src="docs/assets/pinboard.png" width="46%" align="right" alt="Pinboard">

**Pinboard**

A small side design: jot down what you're doing today, archived by day. Sticky notes, pictures, due dates, links to sessions; the desktop build can open it as its own window. Nothing ambitious — it's just pleasant to use.

<br clear="right">

<img src="docs/assets/media-workbench.png" width="46%" align="right" alt="Media workbench">

**Media**

Image, speech and video generation go through one job queue, with a daily quota.

<br clear="right">

<img src="docs/assets/image-annotate.gif" width="46%" align="right" alt="Image annotation">

**Files**

Read and write local files; edit text, Markdown and HTML with Git diffs; preview Word / PDF / Excel / PPT in place; annotate an image on a canvas and hand it back to the agent.

<br clear="right">

<img src="docs/assets/callbacks.png" width="46%" align="right" alt="Scheduled callbacks">

**Scheduled callbacks**

Pick a time: once, every so often, or a cron expression. Three things can happen:

- **Message a session** — as if you'd said something at that moment; the agent carries on and reports back when done
- **Call a quick-app endpoint** — runs your app's backend directly, no model in the loop
- **Run a script** — starts a shell in the working directory and captures the exit code and output tail

All three write a run record — successes and failures are both visible on the page.

<br clear="right">

The core sits in the tray and keeps running when the window is closed; results come back as notifications.

<img src="docs/assets/frontend.png" width="46%" align="right" alt="Desktop, browser, CLI">

**Three entry points**

One resident core, and the desktop app, the browser page and the CLI all share the same frontend.

<br clear="right">

## Where the data lives

Everything stays on your machine; the core only binds `127.0.0.1`. No sign-in after install, and you bring your own model: Zhipu GLM / DeepSeek / SiliconFlow, or any OpenAI-compatible endpoint.

```
data/
├── sessions/<id>/        trace.jsonl · session.json · prefs.json
├── memory/               longterm/ · skills/ · pending-ops.json
├── apps/<app-id>/        quick apps
├── media/                generated images / audio / video
├── workspace/            agent working directory
├── callbacks.json        scheduled callbacks
├── models.json           language models
├── mcp.json              MCP servers
├── topics.json           session tree index
└── pinboard.json         pinboard
```

Installed builds keep data in `%APPDATA%\ezharness\data` (macOS `~/Library/Application Support/ezharness/data`, Linux `~/.config/ezharness/data`); upgrades don't touch it. "Format" on the Settings page wipes everything and restores first-run state.

## Getting started

**1. Install** — download from [Releases](https://github.com/xuanlv2002/ezharness/releases); one package with desktop app + CLI + core.

| Platform | File |
| --- | --- |
| Windows | `ezharness-desktop-v<version>-setup.exe` (adds to PATH) |
| macOS / Linux | `.dmg` / `.AppImage` |

A dmg has no install script, so the CLI is not added to PATH automatically. To get the `ezharness` command, link the bundled CLI (`ezharness.app/Contents/ezharness.exe`) once:

```sh
sudo ln -sfn /Applications/ezharness.app/Contents/ezharness.exe /usr/local/bin/ezharness
```

Ad-hoc signed; if the OS blocks it that is expected — SmartScreen → "More info → Run anyway", macOS right-click → Open; if the CLI is blocked in a terminal, run `xattr -dr com.apple.quarantine /Applications/ezharness.app`.

**2. Add a model** — open the desktop app, pick a preset under **Models** in the sidebar (Zhipu GLM / DeepSeek / SiliconFlow) or fill in an apiKey, and mark it default.

**3. Use it** — go back to chat and just say it. Approval and tool cards appear in the timeline; commands it runs show on the **Terminal** tab, pages it opens on the **Browser** tab; to operate desktop apps, apps outside the allowlist raise a confirmation card and are free of prompts in this session once approved.

**4. CLI**

```sh
ezharness                      # TUI
ezharness chat "one question"  # single shot
ezharness stop                 # stop the core
ezharness server --detach      # headless; open 127.0.0.1:5260 in a browser
```

## Some design notes

<details>
<summary><b>Append-only context</b></summary>

The session archive `trace.jsonl` is append-only. At the water mark it folds in place into a four-part summary; the model sees the summary plus the last two turns, the timeline renders everything with trim cards as lazy-load boundaries. → [Details](https://xuanlv2002.github.io/ezharness/#doc=上下文)

<img src="docs/assets/diagrams/context-lite.svg" alt="Append-only context">

</details>

<details>
<summary><b>Session tree</b></summary>

Fork any message into a new line; long conversations archive into the next generation, and switching lines never cancels a running turn. → [Details](https://xuanlv2002.github.io/ezharness/#doc=会话树)

<img src="docs/assets/diagrams/session-tree-lite.svg" alt="Session tree">

</details>

<details>
<summary><b>Quick app protocol</b></summary>

One directory is one app: `app.quick` declares the endpoints, `APP.md` tells the agent how to call them. → [Details](https://xuanlv2002.github.io/ezharness/#doc=快应用)

<img src="docs/assets/diagrams/quick-app-lite.svg" alt="Quick app protocol">

</details>

<details>
<summary><b>Architecture: one core, three entry points</b></summary>

One resident core holds every capability, with the frontend embedded once; the desktop app, browser and CLI are all just entry points. → [Details](https://xuanlv2002.github.io/ezharness/#doc=架构)

</details>

<details>
<summary><b>Full feature list</b></summary>

| Module | What it does |
| --- | --- |
| Chat | Timeline with tool cards; approval / question / plan-review cards decided in place; parallel `task` forks |
| Shared terminal | One real PTY per tab; you and the agent write to the same shell |
| Shared browser | Embedded real Chromium; locked while the agent works, yours to click when idle |
| Computer use | Screenshot / click / type / scroll native desktop apps; app allowlist/denylist on the Security page, unknown apps raise a confirmation card and are free in this session once approved |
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

## Documentation

The **[docs site](https://xuanlv2002.github.io/ezharness/)** (design notes in Chinese): [Architecture](https://xuanlv2002.github.io/ezharness/#doc=架构) · [Context](https://xuanlv2002.github.io/ezharness/#doc=上下文) · [Session tree](https://xuanlv2002.github.io/ezharness/#doc=会话树) · [Quick apps](https://xuanlv2002.github.io/ezharness/#doc=快应用) · [Skills](https://xuanlv2002.github.io/ezharness/#doc=技能) · [Memory](https://xuanlv2002.github.io/ezharness/#doc=记忆) · [Callbacks](https://xuanlv2002.github.io/ezharness/#doc=定时回调) · [Workspace](https://xuanlv2002.github.io/ezharness/#doc=共享工作区) · [Media](https://xuanlv2002.github.io/ezharness/#doc=多媒体) · [MCP](https://xuanlv2002.github.io/ezharness/#doc=MCP) · [Models](https://xuanlv2002.github.io/ezharness/#doc=模型) · [Tools](https://xuanlv2002.github.io/ezharness/#doc=工具速查) · [Auth & OpenAPI](https://xuanlv2002.github.io/ezharness/#doc=认证与OpenAPI) · [Plan](https://xuanlv2002.github.io/ezharness/#doc=计划) · [Computer use](https://xuanlv2002.github.io/ezharness/#doc=电脑操作)

The agent engine comes from [ezloop](https://github.com/xuanlv2002/ezloop).

## Building from source

Needs [Go 1.26+](https://go.dev/dl/) and [Node.js](https://nodejs.org/). `script\dev.bat` to debug (`script/dev.sh` on macOS / Linux), `script\build.bat` to package into `release\v<version>\`.

## License

[Apache-2.0](LICENSE)
