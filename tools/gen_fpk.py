# -*- coding: utf-8 -*-
"""生成飞牛 fnOS 应用包源目录（fpk/yunremote），并打出 dist/yunremote-<ver>.fpk。

飞牛的应用包 .fpk 就是 tar.gz：根目录放 manifest / config / cmd / app / ICON*.PNG。
官方更稳的做法是在飞牛上用 fnpack build 打包（会自动补 checksum、签名），
本脚本产出的 tar.gz 用于本地自查，正式包用 fnpack 在 NAS 上打。
"""
import io, os, shutil, subprocess, tarfile, sys, json

ROOT = r"E:\个人存储\远程链接\yunremote"
VER = io.open(os.path.join(ROOT, "VERSION"), encoding="utf-8").read().strip()

# 两个版本，同一份代码：
#   member（默认，公开版）：账号数据不在本机，装好填主节点地址就能用
#   master（私有版，只在自家飞牛上装）：账号库、成员、授权、备份全在这台机器
# 主节点版不发布到 GitHub，产物落在 dist-private/（已被 .gitignore 排除）。
_args = sys.argv[1:]
EDITION = "member"
if "--edition" in _args:
    EDITION = _args[_args.index("--edition") + 1]
for _a in _args:
    if _a.startswith("--edition="):
        EDITION = _a.split("=", 1)[1]
EDITION = "master" if EDITION.strip().lower() == "master" else "member"
EDITION_NOTE = ("主节点版：账号库、成员、授权、会话、审计都在这一台上，管理台可管全部数据。"
                if EDITION == "master" else
                "节点版：本机不存用户数据，账号与设备全部走主节点，管理台只调本机基础参数。")

SRC = os.path.join(ROOT, "fpk", "yunremote")
BIN = os.path.join(SRC, "app", "bin")
cmd_dir = os.path.join(SRC, "cmd")
conf_dir = os.path.join(SRC, "config")

for d in (BIN, cmd_dir, conf_dir, os.path.join(SRC, "wizard"), os.path.join(SRC, "app")):
    os.makedirs(d, exist_ok=True)

def w(rel, text, mode=0o644):
    p = os.path.join(SRC, rel)
    os.makedirs(os.path.dirname(p), exist_ok=True)
    data = text.replace("\r\n", "\n").encode("utf-8")
    with open(p, "wb") as f:
        f.write(data)
    os.chmod(p, mode)

# ---------------- manifest ----------------
w("manifest", f"""appname         = yunremote
version         = {VER}
display_name    = 雲远程
desc            = 雲远程是一套自托管的远程控制与内网穿透：装在本机后静默运行，负责让手机或异地电脑连回家里的机器，并把家里的服务映射出去。全部中文，作者 雲晔，开源 AGPL-3.0。{EDITION_NOTE}访问令牌见应用数据目录里的 config.json 与 token.txt。
platform        = x86
os_min_version  = 1.1.3100
source          = thirdparty
maintainer      = 雲晔
maintainer_url  = https://github.com/yunye88/yunremote
distributor     = 雲晔
ctl_stop        = true
checkport       = false
disable_authorization_path = false
# 飞牛桌面点开应用直接进管理台：ui 目录交给 fnOS 桌面渲染
desktop_uidir   = ui
""")

w("config/privilege", """{
    "defaults":
    {
        "run-as": "root"
    },
    "username": "yunremote",
    "groupname": "yunremote"
}
""")
w("config/resource", "{}\n")

# ---------------- cmd/main ----------------
CMD_MAIN = r"""#!/bin/bash
# 只做三件事：起「会合/中继」（hub）、「账号库」（account）和「穿透出口」（node），都可无界面静默跑。
set -u

# 应用中心调用本脚本时的工作目录/环境变量不一定是 app 目录，
# 直接按脚本自身位置推：/var/apps/<app>/cmd → /var/apps/<app>/target/bin
CMD_DIR="$(cd "$(dirname "$0")" && pwd)"
APP_DIR="${CMD_DIR}/../target/bin"
[ -x "${APP_DIR}/yunremote-hub" ] || APP_DIR="${TRIM_APPDEST}/bin"
VAR="${TRIM_PKGVAR}"
CFG="${VAR}/config.json"
LOG="${VAR}/info.log"
HUB_PID="${VAR}/hub.pid"
NODE_PID="${VAR}/node.pid"
APP_USER="${TRIM_USERNAME:-yunremote}"
APP_GROUP="${TRIM_GROUPNAME:-$APP_USER}"
HUB_PORT="${YUNREMOTE_PORT:-8088}"
# 账号服务：桌面端/手机端登录、绑设备、拿授权都走它。它挂了不影响已能连的远控。
ACCOUNT_PORT="${YUNREMOTE_ACCOUNT_PORT:-8090}"
# 节点角色：master=数据本机；member=只转给主节点（安装包生成时写死默认值）
ACCOUNT_MODE="${YUNREMOTE_ACCOUNT_MODE:-__EDITION__}"
ACCOUNT_PID="${VAR}/account.pid"
ACCOUNT_DB="${VAR}/data/account.db"
ADMIN_TXT="${VAR}/account-admin.txt"
# 外网那一路：同进程多开一个 HTTPS 监听，证书直接复用飞牛面板签好的那张
TLS_PORT="${YUNREMOTE_TLS_PORT:-8443}"
TLS_DIR="${VAR}/data/tls"
CERT_REG="/usr/trim/etc/network_cert_all.conf"

mkdir -p "$VAR" 2>/dev/null || exit 1

log() { echo "$(date '+%F %T') - $1" >> "$LOG"; }

token() {
  sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$CFG" 2>/dev/null | head -n1
}

# pid 活着，且确实是我们的可执行文件（防重启后 pid 复用误判）
alive() {
  local pid="${1:-}" bin="$2"
  case "$pid" in ''|*[!0-9]*) return 1 ;; esac
  kill -0 "$pid" 2>/dev/null || return 1
  tr '\0' '\n' < "/proc/$pid/cmdline" 2>/dev/null | grep -Fx -- "$bin" >/dev/null
}

pid_of() { [ -f "$1" ] && head -n1 "$1" | tr -d '[:space:]'; }

ensure_cfg() {
  if [ ! -s "$CFG" ]; then
    local t
    t="$(head -c 48 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)"
    printf '{\n  "listen": ":%s",\n  "data_dir": "%s/data",\n  "lan_cidr": "192.168.0.0/24",\n  "token": "%s"\n}\n' \
      "$HUB_PORT" "$VAR" "$t" > "$CFG"
    chown "$APP_USER:$APP_GROUP" "$CFG" 2>/dev/null
    chmod 600 "$CFG"
    log "生成配置与随机令牌"
  fi
}

# 应用中心就是用应用用户（yunremote）来跑本脚本的，所以别再 runuser 降权
# 账号服务首次启动要有一个管理员：口令随机生成后写进 account-admin.txt，
# 之后每次启动都带上（库里已有账号时服务会忽略这个参数）。
# 用户自己改过口令后可以删掉这个文件，删了也不会再生成（因为库非空）。
ensure_admin_pw() {
  if [ ! -s "$ADMIN_TXT" ]; then
    local pw
    pw="$(head -c 32 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 16)"
    printf 'admin:%s\n' "$pw" > "$ADMIN_TXT"
    chown "$APP_USER:$APP_GROUP" "$ADMIN_TXT" 2>/dev/null
    chmod 600 "$ADMIN_TXT"
    log "已生成账号服务管理员口令（见 account-admin.txt）"
  fi
}

# 从飞牛证书库里挑域名证书，拷进应用自己的目录（应用用户读不到 /usr/trim 下的私钥）。
# 找不到证书就返回空，账号服务只开局域网那一路。
ensure_tls() {
  local want dir src
  want="${YUNREMOTE_TLS_DOMAIN:-nas00.cn}"
  [ -s "${TLS_DIR}/server.crt" ] && [ -s "${TLS_DIR}/server.key" ] && { echo "${TLS_PORT}"; return 0; }
  mkdir -p "$TLS_DIR" 2>/dev/null || return 0
  for dir in $(ls -d /usr/trim/var/trim_connect/ssls/"${want}"/*/ 2>/dev/null); do
    if [ -s "${dir}fullchain.crt" ] && [ -s "${dir}${want}.key" ]; then
      src="$dir"; break
    fi
    if [ -s "${dir}${want}.crt" ] && [ -s "${dir}${want}.key" ]; then
      src="$dir"; break
    fi
  done
  [ -n "${src:-}" ] || { log "没找到 ${want} 的证书，外网 HTTPS 端口不开"; return 0; }
  if [ -s "${src}fullchain.crt" ]; then cp -f "${src}fullchain.crt" "$TLS_DIR/server.crt"
  else cp -f "${src}${want}.crt" "$TLS_DIR/server.crt"; fi
  cp -f "${src}${want}.key" "$TLS_DIR/server.key"
  chown -R "$APP_USER:$APP_GROUP" "$TLS_DIR" 2>/dev/null
  chmod 600 "$TLS_DIR/server.key" 2>/dev/null
  chmod 644 "$TLS_DIR/server.crt" 2>/dev/null
  log "已取用 ${want} 证书，外网 HTTPS 监听 :${TLS_PORT}"
  echo "${TLS_PORT}"
}

# 账号服务不是远控的必要条件，所以它起不来只记日志、不阻塞应用启动
start_account() {
  local pid pw i tlsport extra
  pid="$(pid_of "$ACCOUNT_PID")"
  if alive "$pid" "$APP_DIR/yunremote-account"; then return 0; fi
  if [ ! -x "$APP_DIR/yunremote-account" ]; then
    log "安装包里没有账号服务二进制，跳过"
    return 0
  fi
  ensure_admin_pw
  pw="$(head -n1 "$ADMIN_TXT" 2>/dev/null)"
  mkdir -p "${VAR}/data"
  tlsport="$(ensure_tls)"
  extra=""
  if [ -n "$tlsport" ]; then
    extra="-tls-listen :${tlsport} -tls-cert ${TLS_DIR}/server.crt -tls-key ${TLS_DIR}/server.key"
  fi
  env HOME="$VAR" "$APP_DIR/yunremote-account" \
    -listen ":${ACCOUNT_PORT}" -db "$ACCOUNT_DB" -bootstrap-admin "$pw" -mode "$ACCOUNT_MODE" $extra \
    >> "$LOG" 2>&1 9>&- &
  echo "$!" > "$ACCOUNT_PID"
  for i in $(seq 1 40); do
    if alive "$(pid_of "$ACCOUNT_PID")" "$APP_DIR/yunremote-account" &&
       curl -fsS -m 2 "http://127.0.0.1:${ACCOUNT_PORT}/api/health" >/dev/null 2>&1; then
      log "账号服务已就绪 :${ACCOUNT_PORT}$( [ -n "$tlsport" ] && echo " / https :${tlsport}" )"
      return 0
    fi
    sleep 0.5
  done
  log "账号服务启动超时（远控不受影响）"
  rm -f "$ACCOUNT_PID"
  return 0
}

start_hub() {
  local pid
  pid="$(pid_of "$HUB_PID")"
  if alive "$pid" "$APP_DIR/yunremote-hub"; then return 0; fi
  # 9>&- 很重要：否则子进程继承生命周期锁的句柄，停止时永远抢不到锁
  env HOME="$VAR" "$APP_DIR/yunremote-hub" -config "$CFG" >> "$LOG" 2>&1 9>&- &
  echo "$!" > "$HUB_PID"
  local i
  for i in $(seq 1 60); do
    if alive "$(pid_of "$HUB_PID")" "$APP_DIR/yunremote-hub" &&
       curl -fsS -m 2 -H "X-Token: $(token)" "http://127.0.0.1:${HUB_PORT}/api/status" >/dev/null 2>&1; then
      log "hub 已就绪 :${HUB_PORT}"
      return 0
    fi
    sleep 0.5
  done
  log "hub 启动超时"
  rm -f "$HUB_PID"
  return 1
}

start_node() {
  local pid ip
  pid="$(pid_of "$NODE_PID")"
  if alive "$pid" "$APP_DIR/yunremote-node"; then return 0; fi
  # 用本机内网 IP 注册（写 127.0.0.1 的话，hub 只会记下回环地址，局域网里连不上）
  ip="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{print $7; exit}')"
  [ -n "$ip" ] || ip="127.0.0.1"
  env HOME="$VAR" "$APP_DIR/yunremote-node" serve \
    -hub "http://${ip}:${HUB_PORT}" -token "$(token)" -udp :43000 \
    >> "$LOG" 2>&1 9>&- &
  echo "$!" > "$NODE_PID"
  sleep 1
  alive "$(pid_of "$NODE_PID")" "$APP_DIR/yunremote-node" && { log "node 已启动"; return 0; }
  log "node 启动失败"
  return 1
}

stop_one() {
  local file="$1" bin="$2" pid i
  pid="$(pid_of "$file")"
  if ! alive "$pid" "$bin"; then rm -f "$file"; return 0; fi
  kill -TERM "$pid" 2>/dev/null
  for i in $(seq 1 20); do alive "$pid" "$bin" || break; sleep 0.5; done
  alive "$pid" "$bin" && kill -KILL "$pid" 2>/dev/null
  rm -f "$file"
  log "已停止 $(basename "$bin")"
}

status_app() {
  ensure_cfg 2>/dev/null
  alive "$(pid_of "$HUB_PID")" "$APP_DIR/yunremote-hub" &&
    alive "$(pid_of "$NODE_PID")" "$APP_DIR/yunremote-node"
}

case "${1:-}" in
  start)
    exec 9>"$VAR/lifecycle.lock"; flock -w 60 9 || exit 1
    ensure_cfg || exit 1
    chmod +x "$APP_DIR"/* 2>/dev/null
    # hub 不在时先清掉上次遗留的组网内核，否则新内核会因 11010 端口被占直接退出
    if ! alive "$(pid_of "$HUB_PID")" "$APP_DIR/yunremote-hub"; then
      pkill -x easytier-core 2>/dev/null && { log "清理遗留组网内核"; sleep 1; }
    fi
    start_hub || { stop_one "$NODE_PID" "$APP_DIR/yunremote-node"; exit 1; }
    # 账号服务失败不拖垮应用：远控照样能连，只是登录/绑定暂时不可用
    start_account || log "账号服务未就绪"
    start_node || { stop_one "$ACCOUNT_PID" "$APP_DIR/yunremote-account"; stop_one "$HUB_PID" "$APP_DIR/yunremote-hub"; exit 1; }
    ;;
  stop)
    # 锁住是为了和 start 互斥；万一被历史进程占着也不能拒绝停止，否则面板点"停止"会失效
    exec 9>"$VAR/lifecycle.lock"
    flock -w 5 9 || log "生命周期锁被占用，仍继续停止"
    stop_one "$NODE_PID" "$APP_DIR/yunremote-node"
    stop_one "$ACCOUNT_PID" "$APP_DIR/yunremote-account"
    stop_one "$HUB_PID" "$APP_DIR/yunremote-hub"
    # 兜底：按进程名清掉本应用的残留进程（含组网内核），避免 11010/8088/8090 端口被占
    for name in yunremote-hub yunremote-node yunremote-account easytier-core; do
      pkill -TERM -x "$name" 2>/dev/null
    done
    sleep 2
    for name in yunremote-hub yunremote-node yunremote-account easytier-core; do
      pkill -KILL -x "$name" 2>/dev/null
    done
    rm -f "$HUB_PID" "$NODE_PID" "$ACCOUNT_PID"
    ;;
  status)
    status_app && exit 0 || exit 3
    ;;
  *)
    exit 1
    ;;
esac
"""
w("cmd/main", CMD_MAIN.replace("__EDITION__", EDITION) + "\n", 0o755)

# ---------------- 安装/升级/卸载回调 ----------------
w("cmd/install_init", """#!/bin/bash
# 安装前检查：只允许 x86_64 机器
[ "$(uname -m)" = "x86_64" ] || { echo "本包只支持 x86_64（飞牛常见机型）"; exit 1; }
exit 0
""", 0o755)

w("cmd/install_callback", r"""#!/bin/bash
# 安装后：准备数据目录、令牌；尽量沿用旧的手工部署配置与识别码，避免桌面端要重绑。
set -u
VAR="${TRIM_PKGVAR}"
APP_USER="${TRIM_USERNAME:-yunremote}"
APP_GROUP="${TRIM_GROUPNAME:-$APP_USER}"
CFG="${VAR}/config.json"

mkdir -p "$VAR" || exit 1

# 令牌：优先沿用旧配置里的，保证桌面端已填的令牌继续有效
if [ ! -s "$CFG" ]; then
  if [ -r /opt/yunremote/config.json ]; then
    cp /opt/yunremote/config.json "$CFG" 2>/dev/null && echo "沿用旧配置 /opt/yunremote/config.json" >> "${VAR}/info.log"
  fi
fi
if [ ! -s "$CFG" ]; then
  t="$(head -c 48 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)"
  printf '{\n  "listen": ":8088",\n  "data_dir": "%s/data",\n  "lan_cidr": "192.168.0.0/24",\n  "token": "%s"\n}\n' "$VAR" "$t" > "$CFG"
fi
# 数据目录必须落在应用自己的 var 里（旧手工配置里是 ./data）
if command -v python3 >/dev/null 2>&1; then
  python3 - "$CFG" "$VAR" <<'PYEOF'
import json, sys
p, var = sys.argv[1], sys.argv[2]
d = json.load(open(p, encoding="utf-8"))
d["data_dir"] = var + "/data"
d["listen"] = d.get("listen") or ":8088"
json.dump(d, open(p, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
PYEOF
fi
chmod 600 "$CFG" 2>/dev/null

sed -n 's/.*"token"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$CFG" | head -n1 > "${VAR}/token.txt"

# 识别码：沿用旧的（手工部署时生成的），否则桌面端要把这台机器重新绑定
ID_DIR="${VAR}/.config/yunremote"
mkdir -p "$ID_DIR"
for old in /home/yun/.config/yunremote/identity.dat /root/.config/yunremote/identity.dat; do
  if [ -s "$old" ] && [ ! -s "$ID_DIR/identity.dat" ]; then
    cp "$old" "$ID_DIR/identity.dat" 2>/dev/null && echo "沿用旧识别码 $old" >> "${VAR}/info.log"
  fi
done
mkdir -p "${VAR}/data"

chown -R "$APP_USER:$APP_GROUP" "$VAR" 2>/dev/null
find "$VAR" -type d -exec chmod 700 {} + 2>/dev/null
find "$VAR" -type f -exec chmod 600 {} + 2>/dev/null
chmod 755 "${VAR}/data" 2>/dev/null

echo "雲远程已安装。访问令牌：$(cat "${VAR}/token.txt" 2>/dev/null)" >> "${VAR}/info.log"

# ---- 外网组网：放行辅助脚本 + sudoers（只给这一个脚本免密）+ TUN 能力 ----
NOTE() { echo "$1" >> "${VAR}/info.log"; }
BIN_DIR="${TRIM_APPDEST:-}/bin"
[ -x "${BIN_DIR}/yunremote-net" ] || BIN_DIR="$(cd "$(dirname "$0")/../target/bin" 2>/dev/null && pwd)"
if [ -n "${BIN_DIR:-}" ] && [ -x "${BIN_DIR}/yunremote-net" ]; then
  mkdir -p /usr/local/sbin
  ln -sf "${BIN_DIR}/yunremote-net" /usr/local/sbin/yunremote-net
  if [ -x /usr/local/sbin/yunremote-net ]; then
    NOTE "组网放行脚本已就位"
  else
    NOTE "组网放行脚本链接失败：${BIN_DIR}/yunremote-net"
  fi
  printf '%s ALL=(root) NOPASSWD: /usr/local/sbin/yunremote-net *\n' "$APP_USER" > /etc/sudoers.d/yunremote-net
  chmod 440 /etc/sudoers.d/yunremote-net
  if [ -x /usr/sbin/visudo ]; then
    /usr/sbin/visudo -c >/dev/null 2>&1 \
      || { rm -f /etc/sudoers.d/yunremote-net; NOTE "sudoers 校验失败，已回滚（组网需手工放行）"; }
  fi
else
  NOTE "安装包里缺少放行脚本，组网需手工放行"
fi

SETCAP=""
[ -x /usr/sbin/setcap ] && SETCAP=/usr/sbin/setcap
[ -z "$SETCAP" ] && SETCAP="$(command -v setcap 2>/dev/null || true)"
if [ -f "${BIN_DIR}/easytier-core" ]; then
  chmod +x "${BIN_DIR}/easytier-core"
  if [ -n "$SETCAP" ]; then
    "$SETCAP" cap_net_admin,cap_net_raw+ep "${BIN_DIR}/easytier-core" 2>/dev/null \
      && NOTE "已给组网内核授予建 TUN 能力" \
      || NOTE "组网内核授权失败（外网组网不可用）"
  else
    NOTE "系统缺少 setcap，外网组网不可用"
  fi
fi
exit 0
""", 0o755)

w("cmd/upgrade_init", """#!/bin/bash
exit 0
""", 0o755)

w("cmd/upgrade_callback", r"""#!/bin/bash
# 升级后：二进制权限、数据目录归属归位，配置与识别码原样保留
set -u
VAR="${TRIM_PKGVAR}"
APP_USER="${TRIM_USERNAME:-yunremote}"
APP_GROUP="${TRIM_GROUPNAME:-$APP_USER}"
chmod +x "$(dirname "$0")/../target/bin"/* 2>/dev/null
chmod +x "${TRIM_APPDEST}/bin"/* 2>/dev/null
chown -R "$APP_USER:$APP_GROUP" "$VAR" 2>/dev/null

# 升级后二进制被替换：重设 sudoers 链接与 TUN 能力（setcap 不随文件保留）
BIN_DIR="${TRIM_APPDEST:-}/bin"
[ -x "${BIN_DIR}/yunremote-net" ] || BIN_DIR="$(cd "$(dirname "$0")/../target/bin" 2>/dev/null && pwd)"
if [ -n "${BIN_DIR:-}" ] && [ -x "${BIN_DIR}/yunremote-net" ]; then
  mkdir -p /usr/local/sbin
  ln -sf "${BIN_DIR}/yunremote-net" /usr/local/sbin/yunremote-net
  printf '%s ALL=(root) NOPASSWD: /usr/local/sbin/yunremote-net *\n' "$APP_USER" > /etc/sudoers.d/yunremote-net
  chmod 440 /etc/sudoers.d/yunremote-net
  if [ -x /usr/sbin/visudo ]; then
    /usr/sbin/visudo -c >/dev/null 2>&1 || rm -f /etc/sudoers.d/yunremote-net
  fi
  echo "升级后已恢复组网放行配置" >> "${VAR}/info.log"
fi
SETCAP=""
[ -x /usr/sbin/setcap ] && SETCAP=/usr/sbin/setcap
[ -z "$SETCAP" ] && SETCAP="$(command -v setcap 2>/dev/null || true)"
if [ -f "${BIN_DIR}/easytier-core" ] && [ -n "$SETCAP" ]; then
  "$SETCAP" cap_net_admin,cap_net_raw+ep "${BIN_DIR}/easytier-core" 2>/dev/null \
    && echo "升级后已恢复组网内核 TUN 能力" >> "${VAR}/info.log"
fi
exit 0
""", 0o755)

w("cmd/uninstall_init", """#!/bin/bash
exit 0
""", 0o755)

w("cmd/uninstall_callback", """#!/bin/bash
# 卸载：只收尾进程与锁，数据目录（令牌、识别码）留在 @appdata 里，重装可继续用
set -u
rm -f "${TRIM_PKGVAR}/hub.pid" "${TRIM_PKGVAR}/node.pid" "${TRIM_PKGVAR}/account.pid" "${TRIM_PKGVAR}/lifecycle.lock" 2>/dev/null
exit 0
""", 0o755)

w("cmd/config_init", """#!/bin/bash
exit 0
""", 0o755)
w("cmd/config_callback", """#!/bin/bash
exit 0
""", 0o755)

# ---------------- 组网放行辅助脚本（root 执行，安装包里带一份） ----------------
w("app/bin/yunremote-net", r"""#!/bin/sh
# 雲远程 · 组网放行
# 只做一件事：维护一条 INPUT 规则 —— 允许来自 tun0、目标是本虚拟网段的新连接。
# 飞牛默认 INPUT DROP，缺这条规则时表现为「组网看着正常，但连家里电脑一直超时」。
# 用法：yunremote-net up|down|check [网段]
set -u
IPT=/usr/sbin/iptables
[ -x "$IPT" ] || IPT=$(command -v iptables 2>/dev/null) || exit 1

CIDR="${2:-10.144.144.0/24}"
# 只接受 IPv4 网段写法，挡掉误传
case "$CIDR" in
  *[!0-9./]* | "") echo "bad cidr: $CIDR" >&2; exit 2 ;;
esac

case "${1:-}" in
  up)
    "$IPT" -C INPUT -i tun0 -d "$CIDR" -j ACCEPT 2>/dev/null \
      || "$IPT" -I INPUT 1 -i tun0 -d "$CIDR" -j ACCEPT
    ;;
  down)
    "$IPT" -D INPUT -i tun0 -d "$CIDR" -j ACCEPT 2>/dev/null || true
    ;;
  check)
    "$IPT" -C INPUT -i tun0 -d "$CIDR" -j ACCEPT 2>/dev/null || exit 1
    ;;
  *)
    echo "usage: yunremote-net up|down|check [cidr]" >&2
    exit 1
    ;;
esac
""", 0o755)

# ---------------- 二进制 ----------------
env = dict(os.environ)
env.update({"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0",
            "GOPROXY": "https://goproxy.cn,direct", "GOFLAGS": "-mod=mod"})
go = r"C:\Tools\go\bin\go.exe"

def build(pkg_dir, out_name):
    out = os.path.join(BIN, out_name)
    r = subprocess.run([go, "build", "-trimpath", "-ldflags", "-s -w", "-o", out, "."],
                       cwd=os.path.join(ROOT, pkg_dir), env=env, capture_output=True, text=True)
    if r.returncode != 0:
        print(r.stdout, r.stderr)
        sys.exit("build failed: " + pkg_dir)
    print("built", out_name, os.path.getsize(out) // 1024, "KB")

build("hub", "yunremote-hub")
build(os.path.join("app", "cmd", "yunremote-node"), "yunremote-node")
# 账号服务：独立二进制，跟着包一起发；装好后由 cmd/main 拉起来
build("account", "yunremote-account")

# 组网内核：优先用 dist/ 里的 linux 版，其次环境变量 EASYTIER_CORE 指定
et_candidates = [
    os.environ.get("EASYTIER_CORE", ""),
    os.path.join(ROOT, "dist", "easytier-core-linux-amd64"),
]
et_src = next((p for p in et_candidates if p and os.path.isfile(p)), "")
if et_src:
    shutil.copy2(et_src, os.path.join(BIN, "easytier-core"))
    os.chmod(os.path.join(BIN, "easytier-core"), 0o755)
    print("bundled easytier-core", os.path.getsize(os.path.join(BIN, "easytier-core")) // 1024, "KB")
else:
    print("!! 未找到 easytier-core，外网组网在飞牛上不可用（放一份到 dist/easytier-core-linux-amd64）")

# ---------------- 图标 ----------------
from PIL import Image
ico = Image.open(os.path.join(ROOT, "dist", "icon-1024.png")).convert("RGBA")
ico.resize((256, 256), Image.LANCZOS).save(os.path.join(SRC, "ICON_256.PNG"))
ico.resize((64, 64), Image.LANCZOS).save(os.path.join(SRC, "ICON.PNG"))
print("icons ok")

# ---------------- 飞牛桌面入口（ui/） ----------------
# fnOS 桌面「点开应用」走的是应用包里的 ui 目录：ui/config 描述入口，
# type=iframe 表示在飞牛窗口里内嵌打开，port 指向账号服务的局域网 HTTP 端口，
# url "/" 就是内置的管理台页面。图标放 ui/images/icon_{64,256}.png。
ui_dir = os.path.join(SRC, "app", "ui")
img_dir = os.path.join(ui_dir, "images")
os.makedirs(img_dir, exist_ok=True)
ico.resize((256, 256), Image.LANCZOS).save(os.path.join(img_dir, "icon_256.png"))
ico.resize((64, 64), Image.LANCZOS).save(os.path.join(img_dir, "icon_64.png"))

ui_config = {
    ".url": {
        "yunremote.main": {
            "noDisplay": False,
            "allUsers": False,
            "fileTypes": [],
            "control": {"accessPerm": "editable"},
            "protocol": "http",
            "gatewayPrefix": "",
            "gatewaySocket": "",
            "title": "雲远程 管理台",
            "icon": "images/icon_{0}.png",
            "type": "iframe",
            "port": "8090",
            "url": "/"
        }
    }
}
with open(os.path.join(ui_dir, "config"), "w", encoding="utf-8", newline="\n") as f:
    json.dump(ui_config, f, ensure_ascii=False, indent=2)
print("ui entry ok")

# ---------------- app.tgz：飞牛应用包的真实载荷 ----------------
# 规范：fpk（tar.gz）根目录只放 manifest / config / cmd / ICON*.PNG 与 app.tgz，
# app 目录本身不能直接进包，否则应用中心报「解压 app.tgz 失败」。
# app.tgz 内部以 bin/、ui/ 为根，不带 app/ 前缀。
app_src = os.path.join(SRC, "app")
app_tgz = os.path.join(SRC, "app.tgz")
if os.path.exists(app_tgz):
    os.remove(app_tgz)
with tarfile.open(app_tgz, "w:gz") as tf:
    for base, dirs, files in os.walk(app_src):
        dirs.sort()
        for name in sorted(files):
            full = os.path.join(base, name)
            rel = os.path.relpath(full, app_src).replace("\\", "/")
            ti = tf.gettarinfo(full, arcname=rel)
            ti.uid = ti.gid = 0
            ti.uname = ti.gname = "root"
            # bin/ 下的二进制与脚本必须带执行位，否则装好后起不来（install_callback 也会补一次）
            ti.mode = 0o755 if (rel.startswith("bin/") or rel.endswith(".sh")) else 0o644
            with open(full, "rb") as f:
                tf.addfile(ti, f)
print("app.tgz", os.path.getsize(app_tgz) // 1024, "KB")

# ---------------- fpk 本体（与官方同构的 tar.gz） ----------------
# 主节点版不进版本库、不发 GitHub，落在 dist-private/
dist = os.path.join(ROOT, "dist-private" if EDITION == "master" else "dist")
os.makedirs(dist, exist_ok=True)
tar_path = os.path.join(dist, "yunremote-%s.fpk" % VER)
with tarfile.open(tar_path, "w:gz") as tf:
    for base, dirs, files in os.walk(SRC):
        dirs.sort()
        # app 目录已封进 app.tgz，包里不要再出现它的成员
        if os.path.normpath(base) == os.path.normpath(SRC) and "app" in dirs:
            dirs.remove("app")
        for name in sorted(files):
            full = os.path.join(base, name)
            rel = os.path.relpath(full, SRC).replace("\\", "/")
            ti = tf.gettarinfo(full, arcname=rel)
            ti.uid = ti.gid = 0
            ti.uname = ti.gname = "root"
            with open(full, "rb") as f:
                tf.addfile(ti, f)

# 自检：包内必须有 app.tgz，且不能再有松散 app/ 成员
with tarfile.open(tar_path) as tf:
    names = tf.getnames()
assert "app.tgz" in names, "fpk 里没有 app.tgz"
assert not [n for n in names if n.startswith("app/")], "fpk 里混入了 app/ 目录成员"
print("fpk(tar.gz):", tar_path, os.path.getsize(tar_path) // 1024, "KB",
      "edition=" + EDITION, "members=" + str(len(names)))
