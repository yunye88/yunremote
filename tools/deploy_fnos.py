#!/usr/bin/env python3
"""把雲远程管理面板装到飞牛/Debian 主机上（幂等，保留已有配置）。

用法:
    set YUNREMOTE_PASS=密码
    python tools/deploy_fnos.py --host 192.168.0.21 --user yun [--port 22]

依赖: pip install paramiko
"""
import argparse
import json
import os
import pathlib
import secrets
import sys

import paramiko

ROOT = pathlib.Path(__file__).resolve().parent.parent
LOCAL_BIN = ROOT / "dist" / "yunremote-hub-linux-amd64"
LOCAL_SVC = ROOT / "packaging" / "yunremote-hub.service"

REMOTE_DIR = "/opt/yunremote"
UNIT = "/etc/systemd/system/yunremote-hub.service"


def sh(cli, cmd, pwd=None, sudo=False, timeout=180):
    """sudo 时用 `sudo -S bash -s`：首行喂密码，其余行当脚本，避免引号问题。"""
    if sudo:
        sin, sout, serr = cli.exec_command("sudo -S -p '' bash -s", timeout=timeout)
        sin.write((pwd or "") + "\n" + cmd + "\nexit\n")
    else:
        sin, sout, serr = cli.exec_command(cmd, timeout=timeout)
    sin.flush()
    out = sout.read().decode(errors="replace").strip()
    err = serr.read().decode(errors="replace").strip()
    return sout.channel.recv_exit_status(), out, err


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", required=True)
    ap.add_argument("--user", required=True)
    ap.add_argument("--port", type=int, default=22)
    ap.add_argument("--password", default=os.environ.get("YUNREMOTE_PASS", ""))
    a = ap.parse_args()

    if not a.password:
        import getpass
        a.password = getpass.getpass("SSH 密码: ")
    if not LOCAL_BIN.exists():
        print(f"缺少产物 {LOCAL_BIN}，先跑 python tools/build.py linux")
        return 2
    if LOCAL_BIN.read_bytes()[:4] != b"\x7fELF":
        print("产物不是 ELF（大概是在 Windows 上直接 go build 的），先跑 tools/build.py")
        return 2

    cli = paramiko.SSHClient()
    cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    cli.connect(a.host, port=a.port, username=a.user, password=a.password, timeout=15)
    print("已连接", a.host)

    sftp = cli.open_sftp()
    sftp.put(str(LOCAL_BIN), "/tmp/yunremote-hub")
    sftp.put(str(LOCAL_SVC), "/tmp/yunremote-hub.service")

    rc, old_cfg, _ = sh(cli, f"cat {REMOTE_DIR}/config.json", pwd=a.password, sudo=True)
    keep = rc == 0 and old_cfg.startswith("{")
    token = ""
    if keep:
        token = json.loads(old_cfg).get("token", "")
        print("检测到已有配置，保留 token 与参数")
    else:
        token = secrets.token_urlsafe(24)
        cfg = json.dumps({
            "listen": ":8088", "data_dir": "./data", "lan_cidr": "192.168.0.0/24",
            "id_server": "", "relay": "", "wg_endpoint": "", "token": token,
        }, indent=2) + "\n"
        with sftp.file("/tmp/yunremote-config.json", "w") as f:
            f.write(cfg)
    sftp.close()

    cfg_line = "" if keep else (
        f"install -m 0600 -o yunremote -g yunremote /tmp/yunremote-config.json {REMOTE_DIR}/config.json\n")
    script = f"""set -e
id -u yunremote >/dev/null 2>&1 || useradd --system --home {REMOTE_DIR} --shell /usr/sbin/nologin yunremote
install -d -o yunremote -g yunremote {REMOTE_DIR} {REMOTE_DIR}/data
install -m 0755 -o yunremote -g yunremote /tmp/yunremote-hub {REMOTE_DIR}/yunremote-hub
{cfg_line}install -m 0644 /tmp/yunremote-hub.service {UNIT}
systemctl daemon-reload
systemctl enable yunremote-hub
systemctl restart yunremote-hub
sleep 2
systemctl is-active yunremote-hub
curl -s --max-time 5 -H 'X-Token: {token}' http://127.0.0.1:8088/api/status
echo
"""
    rc, out, err = sh(cli, script, pwd=a.password, sudo=True)
    print(out or err)
    print("TOKEN=" + token)
    return 0 if rc == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
