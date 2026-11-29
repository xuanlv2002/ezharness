@echo off
rem dev: debug script
rem chain: frontend build -> copy dist to core/web/dist -> go build (release/dev/) -> restart core -> npm run start
rem release/dev is the local dev folder: build output AND runtime data live there
rem usage: script\dev.bat [--version 1.0.0]  (--version overrides the build
rem       version for this run only; version.yaml and working tree untouched)
setlocal EnableExtensions
rem enable model dump (print full model input per request to terminal and data/logs/); release builds leave it unset
set "EZ_MODEL_DUMP=1"
cd /d "%~dp0.."
set "ROOT=%cd%"

set "DEV_VERSION="
:parse
if "%~1"=="" goto parsed
if /i "%~1"=="--version" goto take_version
echo [dev] unknown argument: %~1
exit /b 1
:take_version
set "DEV_VERSION=%~2"
shift & shift
goto parse
:parsed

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

echo [dev] building core...
if not exist release\dev mkdir release\dev
cd core
go build -o ..\release\dev\ezharness-core.exe .
if errorlevel 1 exit /b 1
cd ..

echo [dev] building cli...
cd cli
go build -o ..\release\dev\ezharness.exe .
if errorlevel 1 exit /b 1
cd ..

echo [dev] starting core...
set "EZHARNESS_ROOT=%ROOT%\release\dev"
"%ROOT%\release\dev\ezharness.exe" stop >nul 2>&1
"%ROOT%\release\dev\ezharness.exe" server --detach
if errorlevel 1 exit /b 1

echo [dev] starting desktop...
cd desktop
call npm run start
