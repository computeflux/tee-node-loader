#!/bin/bash
set -e

# ============================================================
#  tee-node-loader Linux .deb 打包脚本（CI / 本地通用）
#  用法: ./scripts/package_deb.sh <源二进制> <版本> <输出目录> [架构]
#  产出: <输出目录>/tee-node-loader_<版本>_<架构>.deb
#  依赖: dpkg-deb
#
#  说明: GUI（wails v3）与 serve 无头模式为同一二进制，运行期都链接
#  GTK4/WebKitGTK——即使只在服务器上跑 serve 也需要这些库（Depends 已声明）。
# ============================================================

BIN="$1"
VER="$2"
OUT="${3:-build}"
ARCH="${4:-amd64}"

[ -n "$BIN" ] || { echo "ERROR: 缺少源二进制参数"; exit 1; }
[ -n "$VER" ] || { echo "ERROR: 缺少版本参数"; exit 1; }
[ -f "$BIN" ] || { echo "ERROR: 源二进制不存在: $BIN"; exit 1; }

APP="tee-node-loader"
DEB_NAME="${APP}_${VER}_${ARCH}"
DEB_DIR="$OUT/$DEB_NAME"
DEB_FILE="$OUT/$DEB_NAME.deb"

echo "==> 打包 $DEB_NAME"

rm -rf "$DEB_DIR"
mkdir -p "$DEB_DIR/DEBIAN"
mkdir -p "$DEB_DIR/usr/bin"
mkdir -p "$DEB_DIR/usr/share/applications"
mkdir -p "$DEB_DIR/usr/share/icons/hicolor/256x256/apps"

cp "$BIN" "$DEB_DIR/usr/bin/$APP"
chmod 755 "$DEB_DIR/usr/bin/$APP"

# 图标（可选）：仓库放置 build/appicon.png 后自动带上
if [ -f build/appicon.png ]; then
    cp build/appicon.png "$DEB_DIR/usr/share/icons/hicolor/256x256/apps/$APP.png"
fi

SIZE=$(du -sk "$DEB_DIR" | cut -f1)

cat > "$DEB_DIR/DEBIAN/control" << EOF
Package: $APP
Version: $VER
Section: utils
Priority: optional
Architecture: $ARCH
Installed-Size: $SIZE
Depends: libgtk-4-1, libwebkitgtk-6.0-4
Maintainer: Computeflux
Description: TEE service node one-click deploy & monitoring
 tee-node-loader deploys and monitors a TEE service node
 (docker compose stack + host-side web/GUI dashboard).
 .
 The GUI desktop app and the headless server mode
 (tee-node-loader serve) are the same binary; both link
 GTK4/WebKitGTK (wails v3), hence the runtime dependencies.
EOF

cat > "$DEB_DIR/usr/share/applications/$APP.desktop" << EOF
[Desktop Entry]
Name=Computeflux Minter
Comment=TEE service node deploy & monitoring
Exec=/usr/bin/$APP
Icon=$APP
Type=Application
Categories=Utility;Network;
Terminal=false
StartupNotify=true
EOF

cat > "$DEB_DIR/DEBIAN/postinst" << 'EOF'
#!/bin/bash
set -e
if [ -x "$(command -v update-desktop-database)" ]; then
    update-desktop-database /usr/share/applications || true
fi
if [ -x "$(command -v update-icon-caches)" ]; then
    update-icon-caches /usr/share/icons/hicolor || true
elif [ -x "$(command -v gtk-update-icon-cache)" ]; then
    gtk-update-icon-cache -f /usr/share/icons/hicolor || true
fi
exit 0
EOF
chmod 755 "$DEB_DIR/DEBIAN/postinst"

cat > "$DEB_DIR/DEBIAN/postrm" << 'EOF'
#!/bin/bash
set -e
if [ "$1" = "remove" ] || [ "$1" = "purge" ]; then
    if [ -x "$(command -v update-desktop-database)" ]; then
        update-desktop-database /usr/share/applications || true
    fi
fi
exit 0
EOF
chmod 755 "$DEB_DIR/DEBIAN/postrm"

dpkg-deb --build "$DEB_DIR" "$DEB_FILE" > /dev/null
rm -rf "$DEB_DIR"

echo "==> 完成: $DEB_FILE"
