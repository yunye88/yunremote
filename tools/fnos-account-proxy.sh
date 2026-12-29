#!/usr/bin/env bash
# 在飞牛 NAS（fnOS，Debian 12 + nginx）上给账号服务挂一个域名反向代理。
#
#   sudo bash tools/fnos-account-proxy.sh yun.example.com 8090
#
# 做的事：写 /etc/nginx/conf.d/yun-account.conf → nginx -t → 通过就 reload，
# 不通过自动删除配置并回滚。证书走飞牛面板「安全 → 证书」，本脚本只留占位。
set -euo pipefail

DOMAIN="${1:-}"
PORT="${2:-8090}"
CONF="/etc/nginx/conf.d/yun-account.conf"

if [ -z "$DOMAIN" ]; then
  echo "用法: sudo bash $0 <域名> [账号服务端口，默认 8090]" >&2
  exit 1
fi
if [ ! -d /etc/nginx/conf.d ]; then
  echo "没找到 /etc/nginx/conf.d，这台机器不是 nginx 反代结构" >&2
  exit 1
fi
if ! curl -fsS -m 2 "http://127.0.0.1:${PORT}/api/health" >/dev/null 2>&1; then
  echo "警告: 本机 ${PORT} 端口的账号服务现在没应答，配置照写，等服务起了再生效"
fi

BACKUP=""
if [ -f "$CONF" ]; then
  BACKUP="${CONF}.bak.$(date +%s)"
  cp -f "$CONF" "$BACKUP"
fi

cat > "$CONF" <<EOF
# 雲远程 · 账号服务反向代理（由 tools/fnos-account-proxy.sh 生成）
# 证书两行默认注释掉：先在飞牛面板「安全 → 证书」给 ${DOMAIN} 申请证书，
# 再把 ssl_certificate / ssl_certificate_key 指向面板给出的 pem，并去掉下面两行前的 #
server {
    listen 80;
    server_name ${DOMAIN};
    #listen 443 ssl http2;
    #ssl_certificate     /usr/trim/etc/ssl/${DOMAIN}.pem;
    #ssl_certificate_key /usr/trim/etc/ssl/${DOMAIN}.key;
    #ssl_protocols TLSv1.2 TLSv1.3;

    client_max_body_size 8m;

    location /api/ {
        proxy_pass http://127.0.0.1:${PORT};
        proxy_http_version 1.1;
        proxy_set_header Host              \$host;
        proxy_set_header X-Real-IP         \$remote_addr;
        proxy_set_header X-Forwarded-For   \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_read_timeout 60s;
        proxy_send_timeout 60s;
    }

    # 健康检查放行给监控用
    location = /healthz {
        proxy_pass http://127.0.0.1:${PORT}/api/health;
    }

    location / {
        return 404;
    }
}
EOF

if nginx -t >/dev/null 2>&1; then
  systemctl reload nginx 2>/dev/null || nginx -s reload
  echo "已配置 ${DOMAIN} → 127.0.0.1:${PORT}（配置：${CONF}）"
  echo "桌面端「账号 → 账号服务地址」填 http://${DOMAIN} 或 https://${DOMAIN}"
else
  echo "nginx 配置校验失败，已回滚" >&2
  if [ -n "$BACKUP" ]; then mv -f "$BACKUP" "$CONF"; else rm -f "$CONF"; fi
  nginx -t || true
  exit 1
fi
