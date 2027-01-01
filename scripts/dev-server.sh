#!/bin/sh
# tee-node-loader 面板开发启动脚本（Linux / macOS）
#
# 构建前端与二进制（与 scripts/build.sh 同管线，仅版本号不同）：
#   CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X main.version=dev" \
#     -o bin/tee-node-loader-dev .
# 然后以 serve 模式启动面板（默认监听 0.0.0.0:31000，局域网内浏览器访问）。
# 默认监听 Go 源码 / 内嵌资产（docker-compose.yml、.env.example）/ 前端源码变更，
# 自动重新构建并重启服务。
#
# 与 token-client hack/dev-server.sh 的差异：loader 前端不走 wails bindings
# （纯 fetch /api/*），因此无 generate_bindings 环节；serve 监听用 CLI flag。
#
# 用法:
#   ./scripts/dev-server.sh                     # 监听变更，自动重建并重启
#   ./scripts/dev-server.sh --no-watch          # 只构建并运行一次
#   ./scripts/dev-server.sh --no-frontend       # 跳过前端构建（复用已有 frontend/dist）
#   ./scripts/dev-server.sh --port 31001
#   ./scripts/dev-server.sh --host 127.0.0.1    # 仅本机访问
#   ./scripts/dev-server.sh --help
#
# stack 目录不由本脚本传入：由 config 决定（当前目录 tee-node-loader-state.json，
# 或 TEE_NODE_LOADER_STATE 指定路径）；无状态时在启动目录就地初始化一份。
#
# 环境变量:
#   LOADER_DEV_HOST   监听地址（默认 0.0.0.0，可用 --host 覆盖）
#   LOADER_DEV_PORT   监听端口（默认 31000，可用 --port 覆盖）
#   NPM               包管理器命令（默认 npm）

set -eu

ROOT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT_DIR"

HOST="${LOADER_DEV_HOST:-0.0.0.0}"
PORT="${LOADER_DEV_PORT:-31000}"
PKG="${NPM:-npm}"

BIN_DIR="bin"
BIN_NAME="tee-node-loader-dev"
BIN="$BIN_DIR/$BIN_NAME"

WATCH=1
BUILD_FRONTEND=1
SERVER_PID=""
STAMP=""

usage() {
  cat <<'EOF'
tee-node-loader 面板开发启动脚本（Linux / macOS）

用法:
  ./scripts/dev-server.sh [选项]

选项:
  --no-watch          只构建并运行一次，不监听文件变更
  --no-frontend       跳过前端构建，复用已有 frontend/dist
  --host HOST         监听地址（默认 0.0.0.0；面板含 docker 控制能力，公网/不受信网络暴露请自行加防火墙或反代认证）
  --port PORT         监听端口（默认 31000）
  -h, --help          显示帮助

stack 目录由 config 决定：当前目录 tee-node-loader-state.json（或环境变量
TEE_NODE_LOADER_STATE 指定路径）；无状态时在启动目录就地初始化。

环境变量:
  LOADER_DEV_HOST     监听地址
  LOADER_DEV_PORT     监听端口
  NPM                 包管理器命令（默认 npm）

说明:
  构建管线与 scripts/build.sh 一致（frontend vite build → go build 内嵌 dist），
  仅版本注入 dev；变更监听覆盖 Go 源码、内嵌资产与前端源码。
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --no-watch)
      WATCH=0
      shift
      ;;
    --no-frontend)
      BUILD_FRONTEND=0
      shift
      ;;
    --host)
      [ $# -ge 2 ] || { echo "ERROR: --host requires a value" >&2; exit 1; }
      HOST="$2"
      shift 2
      ;;
    --port)
      [ $# -ge 2 ] || { echo "ERROR: --port requires a value" >&2; exit 1; }
      PORT="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "ERROR: unknown argument: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

stop_server() {
  if [ -n "$SERVER_PID" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
    SERVER_PID=""
  fi
}

cleanup() {
  stop_server
  if [ -n "$STAMP" ]; then
    rm -f "$STAMP"
    STAMP=""
  fi
}

trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "ERROR: $1 not found. $2" >&2
    exit 1
  fi
}

check_linux_build_deps() {
  # Wails 的 Linux 构建（GUI 与 serve 同一二进制）需要这些 pkg-config 开发库。
  if [ "$(uname -s 2>/dev/null || echo unknown)" != "Linux" ]; then
    return 0
  fi
  if ! command -v pkg-config >/dev/null 2>&1; then
    echo "ERROR: pkg-config not found; install it first." >&2
    exit 1
  fi
  if ! pkg-config --exists gtk4 webkitgtk-6.0 libsoup-3.0 gio-unix-2.0 glib-2.0 2>/dev/null; then
    echo "ERROR: missing Wails Linux build dependencies (pkg-config: gtk4 webkitgtk-6.0 libsoup-3.0 gio-unix-2.0 glib-2.0)." >&2
    echo "  Debian/Ubuntu:" >&2
    echo "    sudo apt-get install -y libgtk-4-dev libwebkitgtk-6.0-dev libsoup-3.0-dev libglib2.0-dev pkg-config" >&2
    exit 1
  fi
}

build_frontend() {
  if [ "$BUILD_FRONTEND" != "1" ]; then
    return 0
  fi
  if [ ! -d frontend/node_modules ]; then
    echo "==> Installing frontend dependencies..."
    (cd frontend && "$PKG" install) || return 1
  fi
  echo "==> Building frontend..."
  (cd frontend && "$PKG" run build) || return 1
}

build_server() {
  echo "==> Building dev binary ($BIN)..."
  mkdir -p "$BIN_DIR"
  CGO_ENABLED=1 go build -trimpath \
    -ldflags "-s -w -X main.version=dev" \
    -o "$BIN" . || return 1
}

start_server() {
  echo "==> Starting panel at http://$HOST:$PORT"
  # stack 目录交给 config（state.json）解析；本脚本不再透传 --dir
  "$BIN" serve --listen "$HOST:$PORT" &
  SERVER_PID=$!
}

changed_go_files() {
  # Go 源码 + go.mod/go.sum + 内嵌资产（docker-compose.yml / .env.example 改动也需重嵌）
  find . \
    -path ./frontend -prune -o \
    -path ./bin -prune -o \
    -path ./.git -prune -o \
    -type f \
    \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' -o -name 'docker-compose.yml' -o -name '.env.example' \) \
    ! -name '*_test.go' \
    -newer "$STAMP" -print 2>/dev/null
}

changed_frontend_files() {
  find frontend \
    -path frontend/node_modules -prune -o \
    -path frontend/dist -prune -o \
    -type f \
    -newer "$STAMP" -print 2>/dev/null
}

require_command go "请先安装 Go ≥ 1.26。"
check_linux_build_deps
if [ "$BUILD_FRONTEND" = "1" ]; then
  require_command "$PKG" "请先安装 Node.js / npm，或设置 NPM 指定包管理器。"
fi
if [ "$BUILD_FRONTEND" != "1" ] && [ ! -f frontend/dist/index.html ]; then
  echo "ERROR: frontend/dist/index.html not found; run without --no-frontend first." >&2
  exit 1
fi

echo "==> tee-node-loader dev panel"
if ! build_frontend; then
  echo "ERROR: frontend build failed." >&2
  exit 1
fi
if ! build_server; then
  echo "ERROR: server build failed." >&2
  exit 1
fi
start_server

if [ "$WATCH" != "1" ]; then
  echo "==> Press Ctrl+C to stop."
  wait "$SERVER_PID" || true
  SERVER_PID=""
  exit 0
fi

STAMP="$(mktemp "${TMPDIR:-/tmp}/tee-node-loader-dev-server.XXXXXX")"
touch "$STAMP"
echo "==> Watching for changes (Ctrl+C to stop)..."

while :; do
  sleep 1

  if [ -n "$SERVER_PID" ] && ! kill -0 "$SERVER_PID" 2>/dev/null; then
    wait "$SERVER_PID" 2>/dev/null || true
    SERVER_PID=""
    echo "==> Server exited; waiting for changes to rebuild and restart..." >&2
  fi

  go_changed="$(changed_go_files)"
  fe_changed="$(changed_frontend_files)"
  if [ -z "$go_changed" ] && [ -z "$fe_changed" ]; then
    continue
  fi

  if [ -n "$go_changed" ]; then
    echo "==> Go / embedded-asset changes detected:"
    printf '%s\n' "$go_changed" | sed 's/^/    /'
  fi
  if [ -n "$fe_changed" ]; then
    echo "==> Frontend changes detected."
  fi

  if [ -n "$fe_changed" ]; then
    if ! build_frontend; then
      echo "ERROR: frontend build failed; waiting for next change..." >&2
      touch "$STAMP"
      continue
    fi
  fi
  if ! build_server; then
    echo "ERROR: server build failed; waiting for next change..." >&2
    touch "$STAMP"
    continue
  fi

  stop_server
  start_server
  touch "$STAMP"
done
