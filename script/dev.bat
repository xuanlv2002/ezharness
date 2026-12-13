@echo off
rem dev: debug script (Windows)
rem chain: frontend build -> copy dist to core/web/dist -> go build (release/dev/) -> restart core -> npm run start
rem release/dev is the local dev folder: build output AND runtime data live there
rem usage: script\dev.bat [--version 1.0.0] [--port 5261] [--no-build] [--no-desktop]
rem   --version     override the build version for this run only (version.yaml untouched)
rem   --port        force the core port (default: first free port starting at 5260)
rem   --no-build    skip frontend/go build, restart with existing release\dev binaries
rem   --no-desktop  restart core only, no Electron window (for browser testing / automation)
rem dev build and an installed release can run side by side: different userData
rem and data dir (dev lives in release\dev), so single-instance takes effect separately.
rem NOTE: "npm run start" runs in the foreground (Electron). Run dev.bat in its own
rem       terminal; that console stays busy until the desktop window is closed.
rem NOTE: keep this file ASCII-only. cmd reads .bat in the OEM code page (936 on zh-CN);
rem       UTF-8 comments get mangled and every line turns into "not recognized" errors.
setlocal EnableExtensions
rem enable model dump (print full model input per request to terminal and data/logs/); release builds leave it unset
set "EZ_MODEL_DUMP=1"
cd /d "%~dp0.."
set "ROOT=%cd%"
set "DEV_DIR=%ROOT%\release\dev"
set "CORE_EXE=%DEV_DIR%\ezharness-core.exe"

set "DEV_VERSION="
set "DO_BUILD=1"
set "DO_DESKTOP=1"
set "PORT="
:parse
if "%~1"=="" goto parsed
if /i "%~1"=="--version" goto take_version
if /i "%~1"=="--port" goto take_port
if /i "%~1"=="--no-build" goto take_nobuild
if /i "%~1"=="--no-desktop" goto take_nodesktop
echo [dev] unknown argument: %~1
exit /b 1
:take_version
set "DEV_VERSION=%~2"
shift & shift
goto parse
:take_port
set "PORT=%~2"
shift & shift
goto parse
:take_nobuild
set "DO_BUILD=0"
shift
goto parse
:take_nodesktop
set "DO_DESKTOP=0"
shift
goto parse
:parsed

rem resolve build version: --version wins, else version.yaml
set "VERSION=%DEV_VERSION%"
if not defined VERSION for /f "tokens=2" %%v in ('findstr /b /c:"version:" script\version.yaml') do set "VERSION=%%v"
set "LDFLAGS=-X ezharness/core/internal/config.Version=%VERSION%"

if "%DO_BUILD%"=="1" goto do_build
if not exist "%CORE_EXE%" (
  echo [dev] --no-build but core is missing: %CORE_EXE%
  exit /b 1
)
echo [dev] --no-build: skipping build, restarting existing binaries
if defined DEV_VERSION echo [dev] --version only applies to builds (skipped)
goto build_done

:do_build
if not defined DEV_VERSION goto no_ver
echo [dev] version override: v%DEV_VERSION% (build artifact only, version.yaml untouched)
copy /y "%ROOT%\core\frontend\package.json" "%ROOT%\core\frontend\package.json.devbak" >nul
node -e "const fs=require('fs');const p='core/frontend/package.json';const j=JSON.parse(fs.readFileSync(p,'utf8'));j.version='v'+process.argv[1];fs.writeFileSync(p,JSON.stringify(j,null,2)+'\n')" %DEV_VERSION%
:no_ver

echo [dev] building frontend...
cd core\frontend
call npm run build
set "RC=%errorlevel%"
cd /d "%ROOT%"
if exist "%ROOT%\core\frontend\package.json.devbak" move /y "%ROOT%\core\frontend\package.json.devbak" "%ROOT%\core\frontend\package.json" >nul
if not "%RC%"=="0" exit /b %RC%

powershell -NoProfile -Command "Remove-Item -Recurse -Force core/web/dist -ErrorAction SilentlyContinue; Copy-Item -Recurse core/frontend/dist core/web/dist"

echo [dev] building core (version %VERSION%)...
if not exist "%DEV_DIR%" mkdir "%DEV_DIR%"
cd core
go build -ldflags "%LDFLAGS%" -o "%CORE_EXE%" .
if errorlevel 1 exit /b 1
cd ..

echo [dev] building cli...
cd cli
go build -o "%DEV_DIR%\ezharness.exe" .
if errorlevel 1 exit /b 1
cd ..

:build_done

rem ---------------------------------------------------------------------------
rem Stop every dev core, then DELETE server.json.
rem   1) A stale dev core holding the port makes the desktop shell attach to the
rem      old instance, so this build never takes effect.
rem   2) A leftover server.json makes the shell connect to the WRONG core: the
rem      shell reads server.json first and falls back to ezharness.json. The port
rem      from last run may now belong to the installed release (also 5260 by
rem      default), so the shell would attach to the production core while you
rem      think you are debugging the dev build.
rem HOW: scan listening ports and kill any process whose executable lives under
rem release\dev. Killing by the server.json pid alone is not enough -- a core
rem that lost the pid-file race (or an older run) becomes an orphan that keeps
rem the port and silently pushes the next run onto a higher port. Verify the exe
rem path first: PIDs get reused and a blind kill can take an unrelated process.
rem ---------------------------------------------------------------------------
echo [dev] stopping previous dev core...
powershell -NoProfile -Command "$dev='%DEV_DIR%'.ToLower(); foreach($c in Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue){ $p=Get-Process -Id $c.OwningProcess -ErrorAction SilentlyContinue; if($p -and $p.Path -and $p.Path.ToLower().StartsWith($dev)){ Stop-Process -Id $p.Id -Force; Write-Host ('[dev] stopped pid '+$p.Id+' (port '+$c.LocalPort+')') } }"
if exist "%DEV_DIR%\server.json" del /f /q "%DEV_DIR%\server.json" >nul 2>&1
rem Wait until those ports are really released, otherwise the next core sees them busy.
powershell -NoProfile -Command "$dev='%DEV_DIR%'.ToLower(); for($i=0;$i -lt 30;$i++){ $busy=$false; foreach($c in Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue){ $p=Get-Process -Id $c.OwningProcess -ErrorAction SilentlyContinue; if($p -and $p.Path -and $p.Path.ToLower().StartsWith($dev)){ $busy=$true } }; if(-not $busy){ break }; Start-Sleep -Milliseconds 100 }"
:after_stop

rem ---------------------------------------------------------------------------
rem Port: --port wins; otherwise the first free port from 5260 up.
rem The installed release listens on 5260 by default, so a fixed 5260 made dev
rem unable to start at all -- that is the reason dev.bat could not come up.
rem ---------------------------------------------------------------------------
if defined PORT goto have_port
set "PORT=5261"
for /f %%p in ('powershell -NoProfile -Command "$p=5260; while (Get-NetTCPConnection -LocalPort $p -State Listen -ErrorAction SilentlyContinue) { $p++ }; $p"') do set "PORT=%%p"
:have_port
if not defined PORT set "PORT=5261"

rem App root config: port and data dir. data lives under release\dev so the dev
rem build never touches the installed release's data.
if not exist "%DEV_DIR%\data" mkdir "%DEV_DIR%\data"
set "DATA_ESC=%DEV_DIR:\=\\%\\data"
> "%DEV_DIR%\ezharness.json" echo {
>> "%DEV_DIR%\ezharness.json" echo   "port": %PORT%,
>> "%DEV_DIR%\ezharness.json" echo   "listen": "127.0.0.1",
>> "%DEV_DIR%\ezharness.json" echo   "dataDir": "%DATA_ESC%"
>> "%DEV_DIR%\ezharness.json" echo }
echo [dev] port %PORT%, data dir %DEV_DIR%\data
echo [dev] version %VERSION% (dev and installed release can run together)

echo [dev] starting core...
set "EZHARNESS_ROOT=%DEV_DIR%"
"%DEV_DIR%\ezharness.exe" stop >nul 2>&1
"%DEV_DIR%\ezharness.exe" server --detach
if errorlevel 1 exit /b 1

echo [dev] starting desktop (this console stays busy until the window closes)...
if "%DO_DESKTOP%"=="0" (
  echo [dev] --no-desktop: core is running at http://127.0.0.1:%PORT% , no Electron started
  exit /b 0
)
cd desktop
set "EZHARNESS_CORE_EXE=%CORE_EXE%"
call npm run start
