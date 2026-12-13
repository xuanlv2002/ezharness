#!/bin/bash
# dev: 调试脚本（macOS / Linux 版，对应 dev.bat）
# 链路：frontend build -> 复制 dist 到 core/web/dist -> go build（release/dev/）-> npm run start
# release/dev 是本地调试目录：构建产物与运行时数据都在这里
# dev core 由本脚本管理：启动前停掉上一轮实例，脚本退出时一并停止
#
# 用法：
#   script/dev.sh              自动选端口（5260 被占用则递增）
#   script/dev.sh --port 5270  指定端口
#   script/dev.sh --no-build   跳过构建，直接启动（只改前端/Go 后想快速重启时用）
#   script/dev.sh --version 1.0.0  覆盖本次构建的版本号（测版本检查；只进
#                                 构建产物，version.yaml 与工作区不动）
#
# 开发版与已安装的正式版可以同时开着：两者的 userData 与数据目录都不同
# （开发版在 release/dev 下），单实例锁各算各的，不会互相顶掉。
# 页脚显示的版本号取自 version.yaml（与正式构建一致）。
set -euo pipefail

# 打开 modeldump（每次模型请求全量输入的打印，进终端与 data/logs/）；正式版不设即关闭
export EZ_MODEL_DUMP=1

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

PORT=""
DO_BUILD=1
DEV_VERSION=""
while [ $# -gt 0 ]; do
  case "$1" in
    --port) PORT="${2:-}"; shift 2 ;;
    --no-build) DO_BUILD=0; shift ;;
    --version) DEV_VERSION="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,11p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "[dev] 未知参数: $1" >&2; exit 1 ;;
  esac
done

# Go 不在 PATH 时补上常见安装位置（brew / 官方包 / 用户目录解压）
if ! command -v go >/dev/null 2>&1; then
  for d in /opt/homebrew/bin /usr/local/go/bin "$HOME/sdk/go/bin" "$HOME/go/bin"; do
    [ -x "$d/go" ] && PATH="$d:$PATH" && break
  done
fi
command -v go >/dev/null 2>&1 || { echo "[dev] 找不到 go，请先安装或加入 PATH" >&2; exit 1; }
command -v npm >/dev/null 2>&1 || { echo "[dev] 找不到 npm，请先安装 Node.js" >&2; exit 1; }

DEV_DIR="$ROOT/release/dev"
CORE_EXE="$DEV_DIR/ezharness-core.exe"   # 内核按该文件名查找 core，macOS 下沿用

# 版本号：version.yaml 是唯一来源（--version 可临时覆盖）。core 的版本是构建期
# 注入的（config.Version），不注入会显示 dev——页脚与 /api/app/health 都对不上。
VERSION="$DEV_VERSION"
if [ -z "$VERSION" ]; then
  VERSION="$(sed -n 's/^version:[[:space:]]*//p' script/version.yaml | head -1)"
fi
LDFLAGS="-X ezharness/core/internal/config.Version=${VERSION}"

# 只停本轮 dev 根的 core，并且**删掉 server.json**。
#
# 两件事都必须做：
#   1) 旧进程占着端口时，桌面壳会按 server.json 附着旧实例，本轮构建就不生效
#   2) server.json 残留会让壳连错 core：壳读端口的顺序是 server.json 优先、
#      ezharness.json 兜底。上一次 dev 用的端口（比如 5260）现在可能被正式版
#      占着，壳就会附着到正式版的 core 上，拿着生产数据调试——必须清掉，让它
#      回落到本次 ezharness.json 里刚选的端口。
#
# 杀进程前核对命令行：pid 会被系统复用，照 server.json 里的 pid 盲杀可能杀掉
# 无关进程。
stop_dev_core() {
  local pidf="$DEV_DIR/server.json"
  [ -f "$pidf" ] || return 0
  local pid
  pid=$(sed -n 's/.*"pid": *\([0-9][0-9]*\).*/\1/p' "$pidf" | head -1)
  if [ -n "$pid" ] && ps -p "$pid" -o command= 2>/dev/null | grep -q "$DEV_DIR"; then
    kill "$pid" 2>/dev/null || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
      ps -p "$pid" >/dev/null 2>&1 || break
      sleep 0.2
    done
  fi
  rm -f "$pidf"
}

if [ "$DO_BUILD" = 1 ]; then
  # 版本覆盖：临时改 core/frontend/package.json 让 Vite 把指定版本打进产物，
  # 构建后立即还原（构建失败也还原——RC 延迟退出兜在还原之后）
  VER_PATCHED=0
  if [ -n "$DEV_VERSION" ]; then
    echo "[dev] 版本覆盖：v${DEV_VERSION}（仅本次构建产物，version.yaml 不动）"
    cp core/frontend/package.json core/frontend/package.json.devbak
    VER_PATCHED=1
    node -e 'const fs=require("fs");const p="core/frontend/package.json";const j=JSON.parse(fs.readFileSync(p,"utf8"));j.version="v"+process.argv[1];fs.writeFileSync(p,JSON.stringify(j,null,2)+"\n")' "$DEV_VERSION"
  fi
  echo "[dev] building frontend..."
  RC=0
  ( cd core/frontend && npm run build ) || RC=$?
  if [ "$VER_PATCHED" = 1 ]; then mv core/frontend/package.json.devbak core/frontend/package.json; fi
  if [ "$RC" != 0 ]; then exit "$RC"; fi

  echo "[dev] copying dist -> core/web/dist..."
  rm -rf core/web/dist
  cp -R core/frontend/dist core/web/dist

  echo "[dev] building core（版本 ${VERSION}）..."
  mkdir -p "$DEV_DIR"
  ( cd core && go build -ldflags "$LDFLAGS" -o "$CORE_EXE" . )
  echo "[dev] building cli..."
  ( cd cli && go build -o "$DEV_DIR/ezharness.exe" . )
else
  if [ -n "$DEV_VERSION" ]; then
    echo "[dev] --version 只在构建时生效（--no-build 跳过了构建，忽略）"
  fi
fi

[ -x "$CORE_EXE" ] || { echo "[dev] core 不存在: ${CORE_EXE}（去掉 --no-build 重新构建）" >&2; exit 1; }
chmod +x "$CORE_EXE"

stop_dev_core

# 端口选择：显式指定优先；否则从 5260 起找第一个空闲端口，
# 避免与已在运行的 ezharness 正式版（同样默认 5260）撞车
if [ -z "$PORT" ]; then
  PORT=5260
  while lsof -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1; do
    PORT=$((PORT + 1))
  done
fi

# 应用根配置：端口与数据目录。data 控制在 release/dev 下，与正式版数据隔离
mkdir -p "$DEV_DIR/data"
cat > "$DEV_DIR/ezharness.json" <<EOF
{
  "port": $PORT,
  "dataDir": "$DEV_DIR/data"
}
EOF
echo "[dev] 端口 ${PORT}，数据目录 $DEV_DIR/data"
echo "[dev] 版本 ${VERSION}（开发版与正式版可同时运行）"

if [ ! -d desktop/node_modules ]; then
  echo "[dev] installing desktop deps..."
  # 镜像走环境变量而不是 .npmrc：npm 11 已警告 .npmrc 里的未知键（electron_mirror）
  # 下个大版本将不再传给生命周期脚本，届时 electron 会改从 GitHub 拉二进制（国内不通）
  ( cd desktop && ELECTRON_MIRROR="https://npmmirror.com/mirrors/electron/" \
      ELECTRON_BUILDER_BINARIES_MIRROR="https://npmmirror.com/mirrors/electron-builder-binaries/" \
      npm install )
fi

echo "[dev] starting desktop..."
trap stop_dev_core EXIT
cd desktop
# 显式给应用根：壳据此把 userData 放在 $DEV_DIR/user-data，与安装版互不干扰
EZHARNESS_ROOT="$DEV_DIR" EZHARNESS_CORE_EXE="$CORE_EXE" npm run start
