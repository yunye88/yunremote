#!/usr/bin/env python3
"""把「雲远程 节点」装到飞牛/Debian 主机上并受 systemd 管理（静默运行，无界面）。

用法:
    set YUNREMOTE_PASS=密码
    python tools/deploy_node.py --host 192.168.0.21 --user yun [--token 令牌] [--code 识别码]

做的事：
  1. 上传 dist/yunremote-node-linux-amd64 到 /opt/yunremote/bin/
  2. 写 /home/<user>/.config/yunremote/config.json（已有配置则保留，只补 hub/token）
  3. 装 yunremote-node.service，enable + restart
"""
import argparse
import json
import os
import pathlib
import sys

import paramiko

ROOT = pathlib.Path(__file__).resolve().parent.parent
LOCAL_BIN = ROOT / "dist" / "yunremote-node-linux-amd64"
LOCAL_SVC = ROOT / "packaging" / "yunremote-node.service"

REMOTE_DIR = "/opt/yunremote"
UNIT = "/etc/systemd/system/yunremote-node.service"


def sh(cli, cmd, pwd=None, sudo=False, timeout=180):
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
    ap.add_argument("--token", default="")
    ap.add_argument("--hub", default="")
    ap.add_argument("--code", default="", help="本机识别码（用于写进配置注释/提示）")
    ap.add_argument("--password", default=os.environ.get("YUNREMOTE_PASS", ""))
    a = ap.parse_args()

    if not a.password:
        import getpass
        a.password = getpass.getpass("SSH 密码: ")
    if not LOCAL_BIN.exists():
        print(f"缺少产物 {LOCAL_BIN}，先跑 python tools/build.py node")
        return 2
    if LOCAL_BIN.read_bytes()[:4] != b"\x7fELF":
        print("产物不是 ELF，先跑 tools/build.py 交叉编译")
        return 2

    cli = paramiko.SSHClient()
    cli.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    cli.connect(a.host, port=a.port, username=a.user, password=a.password, timeout=15)
    print("已连接", a.host)

    sftp = cli.open_sftp()
    sftp.put(str(LOCAL_BIN), "/tmp/yunremote-node")
    sftp.put(str(LOCAL_SVC), "/tmp/yunremote-node.service")

    hub = a.hub or f"http://{a.host}:8088"
    home = f"/home/{a.user}"
    cfg_path = f"{home}/.config/yunremote/config.json"

    # 已有配置就只补 hub/token，别覆盖用户改过的东西
    rc, old, _ = sh(cli, f"cat {cfg_path} 2>/dev/null")
    cfg = {}
    if rc == 0 and old.startswith("{"):
        try:
            cfg = json.loads(old)
            print("检测到已有节点配置，保留其余字段")
        except json.JSONDecodeError:
            cfg = {}
    cfg.setdefault("hub", hub)
    cfg.setdefault("device_name", "飞牛NAS")
    cfg.setdefault("udp_addr", ":43000")
    cfg.setdefault("serve_on", True)
    cfg.setdefault("socks_on", False)
    cfg.setdefault("socks_addr", "127.0.0.1:1080")
    cfg.setdefault("forwards", [])
    cfg.setdefault("allow", [])
    cfg["hub"] = hub
    if a.token:
        cfg["token"] = a.token
    if a.code:
        cfg["peer_code"] = ""
    payload = json.dumps(cfg, ensure_ascii=False, indent=2) + "\n"
    with sftp.file("/tmp/yunremote-node-config.json", "w") as f:
        f.write(payload)
    sftp.close()

    script = f"""set -e
GRP=$(id -gn {a.user})
install -d {REMOTE_DIR}/bin
install -m 0755 /tmp/yunremote-node {REMOTE_DIR}/bin/yunremote-node
install -d -o {a.user} -g "$GRP" {home}/.config/yunremote
install -m 0600 -o {a.user} -g "$GRP" /tmp/yunremote-node-config.json {cfg_path}
install -m 0644 /tmp/yunremote-node.service {UNIT}
systemctl daemon-reload
systemctl enable yunremote-node
systemctl restart yunremote-node
sleep 2
systemctl is-active yunremote-node
journalctl -u yunremote-node -n 6 --no-pager | tail -6
"""
    rc, out, err = sh(cli, script, pwd=a.password, sudo=True)
    print(out or err)
    return 0 if rc == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
