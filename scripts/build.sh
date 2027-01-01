#!/usr/bin/env bash
# tee-node-loader 一键构建：前端（npm → dist，被 go:embed 内嵌）→ Go 单二进制。
# 产物: bin/tee-node-loader（GUI + serve 双模式同一文件）。
#
# 用法: bash scripts/build.sh [--version vX.Y.Z]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION="dev"
if [[ "${1:-}" == "--version" && -n "${2:-}" ]]; then
    VERSION="$2"
else
    # 与 CI（release.yml）一致：精确 tag > scripts/.version（bump_version.sh 维护）> git describe
    VERSION="$(git describe --tags --exact-match 2>/dev/null || true)"
    if [ -z "$VERSION" ]; then
        VERSION="$(tr -d '[:space:]' < scripts/.version 2>/dev/null || true)"
    fi
    if [ -z "$VERSION" ]; then
        VERSION="$(git describe --tags --always 2>/dev/null || echo dev)"
    fi
fi

echo "== [1/3] frontend deps =="
if [[ ! -d frontend/node_modules ]]; then
    command -v npm >/dev/null || { echo "✗ 需要 npm（Node 18+）" >&2; exit 1; }
    (cd frontend && npm install --no-audit --no-fund)
else
    echo "   node_modules 已存在，跳过 install"
fi

echo "== [2/3] frontend build =="
(cd frontend && npm run build)

echo "== [3/3] go build (version=$VERSION) =="
mkdir -p bin
# Linux GUI（wails）需要 CGO + GTK4/WebKitGTK 6.0 开发库；仅 serve 模式可 CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o bin/tee-node-loader .

ls -lh bin/tee-node-loader | awk '{print "   ✓ bin/tee-node-loader (" $5 ")"}'
echo "完成：GUI 桌面应用与 serve 无头模式为同一二进制（./bin/tee-node-loader [gui|serve|install|init|...]）"
