#!/usr/bin/env python3
"""在 Debian/飞牛主机上安装 RustDesk 服务端（hbbs + hbbr）。

用法:
    set YUNREMOTE_PASS=密码
    python tools/deploy_hbbs.py --host 192.168.0.21 --user yun --public-host rd.example.com

--public-host 是客户端要连的地址（域名或公网 IP），会写进 hbbs 的 -r 参数。
"""
import argparse
import getpass
import os
import sys

import paramiko

SCRIPT = r"""set -e
cd /tmp && rm -rf rd && mkdir rd && cd rd
URL=$(curl -s --max-time 20 https://api.github.com/repos/rustdesk/rustdesk-server/releases/latest \
      | grep -o 'https://[^"]*rustdesk-server-linux-amd64\.zip' | head -1)
[ -n "$URL" ] || { echo "拿不到 release 地址"; exit 1; }
OK=0
for M in "$URL" "https://gh-proxy.com/$URL" "https://ghfast.top/$URL"; do
  echo "下载: $M"
  if curl -L --max-time 240 -o rd.zip "$M" && [ -s rd.zip ]; then OK=1; break; fi
done
[ $OK -eq 1 ] || { echo "下载失败"; exit 1; }
python3 -c "import zipfile;zipfile.ZipFile('rd.zip').extractall('.')" 2>/dev/null || unzip -o rd.zip
install -d -o yunremote -g yunremote /opt/yunremote/bin /opt/yunremote/data
for B in hbbs hbbr; do
  SRC=$(find . -type f -name $B | head -1)
  install -m 0755 -o yunremote -g yunremote "$SRC" /opt/yunremote/bin/$B
done
cat > /etc/systemd/system/yunremote-hbbs.service <<EOF
[Unit]
Description=雲远程 ID/打洞服务 (hbbs)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=yunremote
Group=yunremote
WorkingDirectory=/opt/yunremote/data
ExecStart=/opt/yunremote/bin/hbbs -r PUBLICHOST:21117
Restart=always
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
cat > /etc/systemd/system/yunremote-hbbr.service <<'EOF'
[Unit]
Description=雲远程 中继服务 (hbbr)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=yunremote
Group=yunremote
WorkingDirectory=/opt/yunremote/data
ExecStart=/opt/yunremote/bin/hbbr
Restart=always
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable yunremote-hbbs yunremote-hbbr
systemctl restart yunremote-hbbs yunremote-hbbr
sleep 3
systemctl is-active yunremote-hbbs yunremote-hbbr
ss -lntu | grep -E '2111[5-9]' || true
echo "PUBKEY=$(cat /opt/yunremote/data/id_ed25519.pub)"
"""


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", required=True)
    ap.add_argument("--user", required=True)
    ap.add_argument("--public-host", required=True, help="客户端连接的域名或公网 IP")
    ap.add_argument("--password", default=os.environ.get("YUNREMOTE_PASS", ""))
    a = ap.parse_args()
    pwd = a.password or getpass.getpass("SSH 密码: ")

    cli = paramiko.SSHClient()
    cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    cli.connect(a.host, username=a.user, password=pwd, timeout=15)
    sin, sout, serr = cli.exec_command("sudo -S -p '' bash -s", timeout=600)
    sin.write(pwd + "\n" + SCRIPT.replace("PUBLICHOST", a.public_host) + "\nexit\n")
    sin.flush()
    out = sout.read().decode(errors="replace")
    err = serr.read().decode(errors="replace")
    print(out)
    if "PUBKEY=" not in out:
        print("ERR:", err[-1200:])
        return 1
    key = out.split("PUBKEY=")[1].split()[0].strip()
    print()
    print("把下面四项写进面板 /api/config：")
    print(f'  id_server  = {a.public_host}:21116')
    print(f'  relay      = {a.public_host}:21117')
    print(f'  wg_endpoint= {a.public_host}:51820')
    print(f'  public_key = {key}')
    return 0


if __name__ == "__main__":
    sys.exit(main())
