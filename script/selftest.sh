#!/bin/bash
# selftest: ezharness 自测通道（macOS / Linux）——不改正式端，起一套隔离实例
#
# 链路：frontend build → go build（core/cli）→ 独立端口与数据目录起 core
#       → 假模型（可选）→ 测试壳（EZHARNESS_TEST=1，独立 userData + CDP 端口）
#       → 跑 script/e2e/*.test.mjs → 收尾清理
#
# 用法：
#   script/selftest.sh                 构建并跑全部用例
#   script/selftest.sh --no-build      跳过构建（只改前端/Go 后快速重跑）
#   script/selftest.sh --keep          跑完不收尾，保留实例供继续用 CDP 操作
#   script/selftest.sh --only settings 只跑文件名含 settings 的用例
#
# 留着的实例怎么用：
#   CDP 端口见输出（默认 9333）；数据目录 release/selftest/data；
#   收尾：script/selftest.sh --stop
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

DEV_DIR="$ROOT/release/selftest"
CORE_EXE="$DEV_DIR/ezharness-core.exe"
CLI_EXE="$DEV_DIR/ezharness.exe"
CORE_PORT="${EZHARNESS_SELFTEST_PORT:-5390}"
FAKE_PORT="${EZHARNESS_FAKE_PORT:-5391}"
CDP_PORT="${EZHARNESS_CDP_PORT:-9333}"

DO_BUILD=1
KEEP=0
ONLY=""
while [ $# -gt 0 ]; do
  case "$1" in
    --no-build) DO_BUILD=0; shift ;;
    --keep) KEEP=1; shift ;;
    --only) ONLY="${2:-}"; shift 2 ;;
    --stop) mode_stop=1; shift ;;
    -h|--help) sed -n '2,18p' "${BASH_SOURCE[0]}"; exit 0 ;;
    *) echo "[selftest] 未知参数: $1" >&2; exit 1 ;;
  esac
done

if ! command -v go >/dev/null 2>&1; then
  for d in /opt/homebrew/bin /usr/local/go/bin "$HOME/sdk/go/bin"; do
    [ -x "$d/go" ] && PATH="$d:$PATH" && break
  done
fi
command -v go >/dev/null 2>&1 || { echo "[selftest] 找不到 go" >&2; exit 1; }

stop_all() {
  [ -f "$DEV_DIR/pids" ] || return 0
  while read -r pid; do kill "$pid" 2>/dev/null || true; done < "$DEV_DIR/pids"
  rm -f "$DEV_DIR/pids"
  echo "[selftest] 已停止自测实例"
}

if [ "${mode_stop:-}" = "1" ]; then stop_all; exit 0; fi

stop_all

# 测试壳依赖 Electron 运行时：没装过则自动装。必须走国内镜像——直连 GitHub 在国内
# 基本不通，曾因此卡了 4 分多钟（npm 本身走 npmmirror，Electron 二进制是另一下载器）
if [ ! -x desktop/node_modules/.bin/electron ] || [ ! -d desktop/node_modules/electron/dist ]; then
  echo "[selftest] installing Electron runtime (npmmirror)..."
  # 镜像给环境变量（electron 官方入口）：npm 11 开始警告 .npmrc 里的未知键，
  # 下个大版本不再传给生命周期脚本
  ( cd desktop && [ -d node_modules ] || ELECTRON_MIRROR="https://npmmirror.com/mirrors/electron/" \
      ELECTRON_BUILDER_BINARIES_MIRROR="https://npmmirror.com/mirrors/electron-builder-binaries/" \
      npm install )
  ( cd desktop && ELECTRON_MIRROR="https://npmmirror.com/mirrors/electron/" node node_modules/electron/install.js )
fi

if [ "$DO_BUILD" = 1 ]; then  echo "[selftest] building frontend..."
  ( cd core/frontend && npm run build )
  echo "[selftest] copying dist -> core/web/dist..."
  rm -rf core/web/dist
  cp -R core/frontend/dist core/web/dist
  echo "[selftest] building core & cli..."
  mkdir -p "$DEV_DIR"
  ( cd core && go build -o "$CORE_EXE" . )
  ( cd cli && go build -o "$CLI_EXE" . )
fi
[ -x "$CORE_EXE" ] || { echo "[selftest] core 不存在: $CORE_EXE（去掉 --no-build 重新构建）" >&2; exit 1; }

# 端口占用检查：被占就换，避免与正式端（5260）或上一轮残留撞车
pick_port() {
  local p="$1"
  while lsof -nP -iTCP:"$p" -sTCP:LISTEN >/dev/null 2>&1; do p=$((p + 1)); done
  echo "$p"
}
CORE_PORT=$(pick_port "$CORE_PORT")
FAKE_PORT=$(pick_port "$FAKE_PORT")
CDP_PORT=$(pick_port "$CDP_PORT")

mkdir -p "$DEV_DIR/data"
printf '{\n  "port": %s,\n  "dataDir": "%s"\n}\n' "$CORE_PORT" "$DEV_DIR/data" > "$DEV_DIR/ezharness.json"
echo "[selftest] core 端口 ${CORE_PORT}，假模型 ${FAKE_PORT}，CDP ${CDP_PORT}，数据 ${DEV_DIR}/data"

: > "$DEV_DIR/pids"
cleanup() {
  if [ "$KEEP" = 1 ]; then
    echo "[selftest] --keep：实例保留。CDP=$CDP_PORT core=http://127.0.0.1:$CORE_PORT 数据=$DEV_DIR/data"
    echo "[selftest] 收尾：script/selftest.sh --stop"
    return
  fi
  stop_all
}
trap cleanup EXIT

# 假模型：有用例需要才起（按需，端口固定给出）
node script/e2e/fakemodel.mjs "$FAKE_PORT" script/e2e/scripts/term-run.json &
echo $! >> "$DEV_DIR/pids"

# core：独立数据目录（全新，走默认密码静默登录）
EZHARNESS_MODEL_DUMP= "$CORE_EXE" --root "$DEV_DIR" &
echo $! >> "$DEV_DIR/pids"

for i in $(seq 1 60); do
  curl -fsS "http://127.0.0.1:$CORE_PORT/api/app/health" >/dev/null 2>&1 && break
  sleep 0.5
done
curl -fsS "http://127.0.0.1:$CORE_PORT/api/app/health" >/dev/null || { echo "[selftest] core 未就绪" >&2; exit 1; }
echo "[selftest] core 就绪"

# 安全配置用例要从"老用户的旧文件"起测：旧格式（完整表数组）、缺后来新增的项、
# 含一个已删工具的键。文件在 core 启动时读取，所以必须在起 core 之前放好——
# 这里在 selftest 的数据目录里放一份；用例跑完后会把它收敛成纯值表。
cat > "$DEV_DIR/data/toolRules.json" <<'LEGACY'
[
  {"key":"read_file","level":"auto","list":[]},
  {"key":"write_file","level":"ask","list":[]},
  {"key":"terminal","level":"ask","list":[]},
  {"key":"old_removed_tool","level":"auto","list":[]}
]
LEGACY

# 把假模型配成主模型（OpenAI 兼容端点），用例才能端到端跑 agent 轮
python3 - "$DEV_DIR/data" "$FAKE_PORT" <<'PY'
import json, sys, pathlib
data, port = sys.argv[1], sys.argv[2]
p = pathlib.Path(data) / 'models.json'
cfg = json.loads(p.read_text()) if p.exists() else {'main': []}
fake = {'name': 'fakemodel', 'baseUrl': f'http://127.0.0.1:{port}/v1', 'apiKey': 'fake', 'enabled': True,
        'vision': True, 'contextWindow': 200000, 'protocol': 'openai'}
cfg['main'] = [fake] + [m for m in cfg.get('main', []) if m.get('name') != 'fakemodel' and not m.get('enabled')]
p.write_text(json.dumps(cfg, ensure_ascii=False, indent=2))
PY

# 测试壳：独立 userData（与正式端并存）、无托盘/悬浮球、CDP 端口
EZHARNESS_TEST=1 EZHARNESS_ROOT="$DEV_DIR" EZHARNESS_CDP_PORT="$CDP_PORT" \
  EZHARNESS_CORE_EXE="$CORE_EXE" ./desktop/node_modules/.bin/electron desktop &
echo $! >> "$DEV_DIR/pids"

echo "[selftest] 等桌面壳 CDP 就绪..."
for i in $(seq 1 80); do
  curl -fsS "http://127.0.0.1:$CDP_PORT/json" >/dev/null 2>&1 && break
  sleep 0.5
done
curl -fsS "http://127.0.0.1:$CDP_PORT/json" >/dev/null || { echo "[selftest] 壳未就绪（CDP 不可用）" >&2; exit 1; }

# 跑用例
export EZ_SELFTEST_CDP="$CDP_PORT" EZ_SELFTEST_CORE="http://127.0.0.1:$CORE_PORT" EZ_SELFTEST_DATA="$DEV_DIR/data" EZ_SELFTEST_FAKE="http://127.0.0.1:$FAKE_PORT"
fail=0
for f in script/e2e/*.test.mjs; do
  [ -n "$ONLY" ] && [[ "$f" != *"$ONLY"* ]] && continue
  echo; echo "════════ $(basename "$f") ════════"
  if node "$f"; then echo "  ▸ PASS $(basename "$f")"; else echo "  ▸ FAIL $(basename "$f")"; fail=1; fi
done

if [ "$fail" = 1 ]; then echo "[selftest] 有用例失败" >&2; exit 1; fi
echo "[selftest] 全部通过"
