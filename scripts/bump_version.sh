#!/bin/bash
set -e

# ============================================================
#  tee-node-loader 版本提交脚本（参考 token-client hack/bump_version.sh）
#  递增版本号 → 更新 scripts/.version → git commit → tag → push（分支 + tag）
#  push 的 tag 自动触发 .github/workflows/release.yml（linux amd64/x86_64
#  二进制 + deb → 发布 GitHub Release）。
#
#  用法:
#    ./scripts/bump_version.sh              # patch 递增: 0.1.0 -> 0.1.1
#    ./scripts/bump_version.sh minor        # minor 递增: 0.1.0 -> 0.2.0
#    ./scripts/bump_version.sh major        # major 递增: 0.1.0 -> 1.0.0
#    ./scripts/bump_version.sh 1.2.3        # 直接指定版本
#    ./scripts/bump_version.sh --dry-run    # 只打印将执行的动作
# ============================================================

DIR="$(cd "$(dirname "$0")" && pwd)"
cd "$DIR/../"

VERSION_FILE="scripts/.version"

# ── dry-run 模式 ─────────────────────────────────────────
DRY=false
if [ "$1" = "--dry-run" ]; then
    DRY=true
    shift
fi

# ── 当前版本（scripts/.version；缺失回落 0.1.0）─────────
CURRENT="$(cat "$VERSION_FILE" 2>/dev/null | tr -d '[:space:]')"
[ -z "$CURRENT" ] && CURRENT="0.1.0"

ARG="${1:-patch}"

case "$ARG" in
    patch|minor|major)
        IFS='.' read -r MAJ MIN PAT <<< "$CURRENT"
        case "$ARG" in
            patch) PAT=$((PAT + 1)) ;;
            minor) MIN=$((MIN + 1)); PAT=0 ;;
            major) MAJ=$((MAJ + 1)); MIN=0; PAT=0 ;;
        esac
        NEW="$MAJ.$MIN.$PAT"
        ;;
    *)
        if ! echo "$ARG" | grep -qE '^[0-9]+\.[0-9]+\.[0-9]+$'; then
            echo "ERROR: invalid version: $ARG (expected: patch|minor|major|X.Y.Z)"
            exit 1
        fi
        NEW="$ARG"
        ;;
esac

echo "==> Version bump: $CURRENT -> $NEW"

# tag 已存在则直接报错退出（避免推到一半失败）
if git rev-parse "v$NEW" >/dev/null 2>&1; then
    echo "ERROR: tag v$NEW 已存在，换一个版本号"
    exit 1
fi

# ── 未提交更改检查 ───────────────────────────────────────
CHANGED=$(git status --porcelain | grep -v '^??' | head -20)
if [ -n "$CHANGED" ] && [ "$DRY" != "true" ]; then
    echo ""
    echo "!! 有未提交的更改（本脚本只提交 $VERSION_FILE，其余保持未提交）："
    echo "$CHANGED"
    echo ""
    read -r -p "继续？[y/N] " CONFIRM
    if [ "$CONFIRM" != "y" ] && [ "$CONFIRM" != "Y" ]; then
        echo "已取消"
        exit 1
    fi
fi

# ── 更新版本文件 ─────────────────────────────────────────
if [ "$DRY" = "true" ]; then
    echo "==> 将更新 $VERSION_FILE: $CURRENT -> $NEW"
else
    printf '%s' "$NEW" > "$VERSION_FILE"
    echo "==> 已更新 $VERSION_FILE"
fi

# ── git commit + tag + push ──────────────────────────────
if [ "$DRY" = "true" ]; then
    echo ""
    echo "  [dry-run] 将执行："
    echo "    git add $VERSION_FILE"
    echo "    git commit -m \"Bump version to v$NEW\"（版本文件无变化时跳过空提交）"
    echo "    git tag v$NEW && git push origin <分支> v$NEW"
    echo ""
    exit 0
fi

git add "$VERSION_FILE"
if git diff --cached --quiet; then
    echo "==> 版本文件无变化（发布既有版本），跳过提交"
else
    GIT_EDITOR=true git commit -m "Bump version to v$NEW"
fi
git tag "v$NEW"

BRANCH=$(git rev-parse --abbrev-ref HEAD)
echo "==> 推送 $BRANCH 与 tag v$NEW ..."
git push origin "$BRANCH"
git push origin "v$NEW"

echo ""
echo "  ✅ v$NEW 已提交并推送"
echo ""
echo "  下一步（自动）："
echo "    push 的 tag v$NEW 会自动触发 GitHub Actions"
echo "    （.github/workflows/release.yml：linux amd64 构建"
echo "      tee-node-loader-linux-<arch> + .deb → 合并 SHA256SUMS → 发布 Release）"
echo ""
