@echo off
rem build: versioned full build (version source: script/version.yaml), windows local build
rem chain: frontend build -> copy dist to core/web/dist -> core/cli go build (release/dev/) -> electron-builder
rem output:
rem   release\v<version>\ezharness-desktop-v<version>-setup.exe   NSIS installer (desktop + core + cli)
rem cross-platform builds (win/linux/macos) run in CI: .github/workflows/build.yml
rem NOTE: keep this file PURE ASCII -- cmd parses .bat in the OEM codepage, so a UTF-8
rem comment is decoded into bytes that can swallow the line end and run as a command
setlocal EnableExtensions
cd /d "%~dp0.."

for /f "tokens=2 delims=: " %%v in ('findstr /b /c:"version:" script\version.yaml') do set VERSION=%%v
if not defined VERSION exit /b 1

rem sync version: frontend gets v-prefixed string (footer: ezharness-v<version>), desktop gets bare semver
node script\sync-version.js
if errorlevel 1 exit /b 1

echo [build] building frontend...
cd core\frontend
call npm run build
if errorlevel 1 exit /b 1
cd ..\..

powershell -NoProfile -Command "Remove-Item -Recurse -Force core/web/dist -ErrorAction SilentlyContinue; Copy-Item -Recurse core/frontend/dist core/web/dist"

echo [build] building core...
if not exist release\dev mkdir release\dev
cd core
rem build core as a console-subsystem app (no -H windowsgui). The launcher spawns core
rem hidden, so core has no console and allocates a hidden one itself at startup
rem (core/console_windows.go); its console children (cmd.exe, git, taskkill, MCP server)
rem attach to that console instead of flashing their own black boxes
go build -trimpath -ldflags "-s -w -X ezharness/core/internal/config.Version=%VERSION%" -o ..\release\dev\ezharness-core.exe .
if errorlevel 1 exit /b 1
cd ..

echo [build] building cli...
cd cli
go build -trimpath -ldflags "-s -w -X main.version=%VERSION%" -o ..\release\dev\ezharness.exe .
if errorlevel 1 exit /b 1
cd ..

echo [build] packaging desktop (electron-builder)...
cd desktop

rem 镜像给环境变量（electron-builder 官方入口）：npm 11 开始警告 .npmrc 里的
rem 未知键（electron_mirror），下个大版本不再传给生命周期脚本
set ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/
set ELECTRON_BUILDER_BINARIES_MIRROR=https://npmmirror.com/mirrors/electron-builder-binaries/

call npx electron-builder --win --publish never --config.directories.output=../release/v%VERSION%
if errorlevel 1 exit /b 1
cd ..

echo.
echo build done:
echo   release\v%VERSION%\ezharness-desktop-v%VERSION%-setup.exe
