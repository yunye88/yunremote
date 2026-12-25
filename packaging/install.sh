#!/usr/bin/env bash
# 雲远程 管理面板安装脚本（Debian / 飞牛 fnOS）
# 用法: sudo bash install.sh /path/to/yunremote-hub
set -euo pipefail

BIN_SRC="${1:-./yunremote-hub}"
APP_DIR=/opt/yunremote
SERVICE=yunremote-hub

if [[ $EUID -ne 0 ]]; then
  echo "请用 root 运行"; exit 1
fi
if [[ ! -f "$BIN_SRC" ]]; then
  echo "找不到二进制: $BIN_SRC"; exit 1
fi

id -u yunremote >/dev/null 2>&1 || useradd --system --home "$APP_DIR" --shell /usr/sbin/nologin yunremote

install -d -o yunremote -g yunremote "$APP_DIR" "$APP_DIR/data"
install -m 0755 -o yunremote -g yunremote "$BIN_SRC" "$APP_DIR/yunremote-hub"
[[ -f "$APP_DIR/config.json" ]] || install -m 0600 -o yunremote -g yunremote /dev/null "$APP_DIR/config.json"

install -m 0644 "$(dirname "$0")/yunremote-hub.service" "/etc/systemd/system/${SERVICE}.service"
systemctl daemon-reload
systemctl enable --now "$SERVICE"

echo "已启动: systemctl status $SERVICE"
echo "面板地址: http://<本机IP>:8088/"
