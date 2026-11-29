<div align="center">

<img src="docs/assets/avatar.webp" width="120" alt="ezharness">

# ezharness

**An AI that lives on your machine, not in a browser tab.**

Files, shells, web pages, images, voices and videos; it settles into a dedicated workbench.

[![Release](https://img.shields.io/github/v/release/xuanlv2002/ezharness?logo=github)](https://github.com/xuanlv2002/ezharness/releases)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-0078D6)](https://github.com/xuanlv2002/ezharness/releases)
[![License](https://img.shields.io/badge/license-Apache--2.0-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-online-38bdf8?logo=readthedocs)](https://xuanlv2002.github.io/ezharness/)
[![Go Version](https://img.shields.io/badge/go-1.26%2B-00ADD8?logo=go)](https://go.dev)
[![Frontend](https://img.shields.io/badge/frontend-Svelte%205-ff3e00?logo=svelte)](https://svelte.dev)
[![Desktop](https://img.shields.io/badge/desktop-Electron-47848f?logo=electron)](https://www.electronjs.org/)

[简体中文](README.md) · **English**

</div>

<p align="center">
  <img src="docs/assets/demo.gif" alt="ezharness" width="860">
</p>

A desktop agent workbench. It works in the terminal, browser and files directly; the tools it makes, the processes it learns and the preferences it records stay for next time.

## Features

| | |
| --- | --- |
| **One shared environment** | The same shell, the same native page; visible at all times, with take-over when needed, and the address bar locked while the agent works |
| **Output that stays** | Processes become skills, then settle into quick apps; preferences become memory, routines become scheduled jobs |
| **A session tree** | Fork any message, archive into a new generation, keep branches running in the background |
| **One machine, one core, any model** | One installer with three entry points; files, keys and data stay here; point it at any model endpoint |

## What it can do

- **File cleanup**: "Sort Downloads by project, number duplicate names." It walks the folders and renames the files.
- **Fix a bug**: reads the code, runs the tests, keeps going until they pass.
- **Research**: "Pull the prices from these sites into a table." It opens pages, pages through, reads tables.
- **Iterate on design**: screenshot it, circle what to change, send it back; it edits, and the change shows.
- **Make media**: posters, voiceovers and short clips, queued in one workbench.
- **Build a small tool**: "Make a pomodoro timer." Open it, pin it to the sidebar, call it again later.
- **Automate on a schedule**: a daily report at nine, an hourly sync, a backup script.
- **Wire things up**: turn a settled flow into a quick app, so code runs it instead of the model re-deriving it every time.

## Screenshots

<p align="center">
  <img src="docs/assets/workspace-term.png" width="32%" alt="Shared terminal">
  <img src="docs/assets/workspace-browser.png" width="32%" alt="Shared browser">
  <img src="docs/assets/quick-app1.png" width="32%" alt="Quick app">
</p>
<p align="center"><sub>Shared terminal · Shared browser · Quick app (old screenshots, to be updated)</sub></p>

<p align="center">
  <img src="docs/assets/media-workbench.png" width="49%" alt="Media workbench">
  <img src="docs/assets/image-annotate.gif" width="49%" alt="Image annotation">
</p>
<p align="center"><sub>Media workbench · Image annotation</sub></p>

## It accumulates

| What stays | What it becomes |
| --- | --- |
| A process explained once | A skill it follows step by step |
| A flow that settles | A quick app, pinned to the sidebar or run by code |
| Confirmed preferences | Long-term memory, for projects and habits |
| Frequent tasks | Scheduled jobs that run on time |

The workbench grows with use.

## Getting started

Download from [Releases](https://github.com/xuanlv2002/ezharness/releases):

- **Windows** — `ezharness-desktop-v<version>-setup.exe` installs the desktop app, the CLI and core; the installer adds the install directory to PATH. Config and data live in `%APPDATA%\ezharness` and survive upgrades.
- **macOS / Linux** — the `.dmg` / `.AppImage` bundles all three.
- **Headless server** — run `ezharness-core.exe` (or `ezharness server --detach`) and open `http://127.0.0.1:<port>`.

All three clients sign in silently with the default password `ezharness`; there is no login page. The OpenAPI has no default token — the agent creates one when needed.

1. Open **Models**, enter an API key and pick the default model for new sessions. For images, speech or video, configure those models under **Media · Models & quotas**.
2. Go back to chat and hand over a task. The bar above the input switches this session's model, reasoning effort and approval level.
3. When it needs a person (approval, a question, a plan review), a decision card appears in the timeline and the notification bell rings.

Every platform ships a `SHA256SUMS` file. Builds are ad-hoc signed; if the OS blocks them (Windows SmartScreen → "More info → Run anyway"; macOS right-click → Open), that is expected.

## What it is made of

Three executables and one resident core. The CLI and desktop app are both clients; neither stops the core on exit.

```mermaid
flowchart TB
    CLI["ezharness.exe · CLI / TUI"]
    DESK["ezharness-desktop.exe · Electron shell"]
    WEB["Browser (web mode)"]
    CORE["ezharness-core.exe · Go + gin · resident single instance<br/>REST / SSE / WS · agent engine · embedded UI"]
    HE["Headless browser<br/>chromedp → local Chrome/Edge"]
    CLI -- "ensureCore: attach or spawn" --> CORE
    DESK -- "ensureCore: attach or spawn" --> CORE
    WEB -- "silent default-password login" --> CORE
    CORE -. "browser bridge (preferred when desktop is present)" .-> DESK
    CORE -. "fallback when the bridge is absent" .-> HE
```

API auth uses `EzHarnessToken`; scripts and quick apps call `/api/open/*` with `EzHarnessOpenToken`. See [Three-part architecture](docs/md/三分架构.md) (Chinese). The agent engine comes from the sister repo [ezloop](https://github.com/xuanlv2002/ezloop).

## Documentation

The **[docs site](https://xuanlv2002.github.io/ezharness/)** has a Chinese/English toggle. The design notes are in Chinese:

[Architecture](docs/md/三分架构.md) · [Models](docs/md/模型配置.md) · [Media](docs/md/多媒体.md) · [Sessions](docs/md/session设计.md) · [Context](docs/md/上下文设计.md) · [Collaboration](docs/md/协同设计.md) · [Quick apps](docs/md/快应用.md) · [Schedules](docs/md/定时回调.md) · [Tools](docs/md/external.md) · [OpenAPI](docs/md/认证与openapi.md) · [Skills](docs/md/skill设计.md) · [MCP](docs/md/mcp设计.md) · [Planning](docs/md/plan设计.md) · [Design](docs/md/设计理念.md)

## Building from source

Prerequisites: [Go 1.26+](https://go.dev/dl/) and [Node.js](https://nodejs.org/). The version has a single source of truth in `script/version.yaml`:

```sh
script\dev.bat      # debug: build frontend + core/cli, run Electron
script\build.bat    # release: package into release\v<version>\

script/dev.sh       # macOS / Linux equivalent
```

To modify [ezloop](https://github.com/xuanlv2002/ezloop) itself, point the `replace` in `core/go.mod` at a local checkout.

## License

[Apache-2.0](LICENSE)

---

<div align="center">

**ezharness** — tried it, liked it, sharing it.

</div>
