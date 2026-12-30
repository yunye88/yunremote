#!/usr/bin/env python3
"""雲远程构建脚本：一处产出全部二进制，并校验产物格式（防止把 PE 当 ELF 传到飞牛）。

用法:
    python tools/build.py             # 全部：面板 + 身份工具
    python tools/build.py hub         # 只出管理面板
    python tools/build.py id          # 只出身份工具
    python tools/build.py hub:linux   # 只出面板的 Linux 版
"""
import os
import pathlib
import shutil
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
DIST = ROOT / "dist"
GO = os.environ.get("GO_BIN", r"C:\Tools\go\bin\go.exe")

# 包名 -> {目标名: (源码目录, GOOS, GOARCH, 产物名)}
PACKAGES = {
    "hub": {
        "dir": ROOT / "hub",
        "targets": {
            "linux": ("linux", "amd64", "yunremote-hub-linux-amd64"),
            "windows": ("windows", "amd64", "yunremote-hub.exe"),
            "arm64": ("linux", "arm64", "yunremote-hub-linux-arm64"),
        },
    },
    "id": {
        "dir": ROOT / "identity",
        "pkg": "./cmd/yunremote-id",
        "targets": {
            "linux": ("linux", "amd64", "yunremote-id-linux-amd64"),
            "windows": ("windows", "amd64", "yunremote-id.exe"),
            "arm64": ("linux", "arm64", "yunremote-id-linux-arm64"),
        },
    },
    "peer": {
        "dir": ROOT / "channel",
        "pkg": "./cmd/yunremote-peer",
        "targets": {
            "linux": ("linux", "amd64", "yunremote-peer-linux-amd64"),
            "windows": ("windows", "amd64", "yunremote-peer.exe"),
            "arm64": ("linux", "arm64", "yunremote-peer-linux-arm64"),
        },
    },
    "desktop": {
        "dir": ROOT / "app",
        "pkg": "./cmd/yunremote-desktop",
        # GUI 子系统：双击不再弹黑框控制台，日志写到 %LOCALAPPDATA%\YunRemote\logs
        "gui": True,
        # 把 installer/icon.ico 与版本信息塞进 exe（任务栏、Alt+Tab、文件属性都靠它）
        "winres": True,
        "targets": {
            "windows": ("windows", "amd64", "yunremote-desktop.exe"),
        },
    },
    "mesh": {
        # Windows 服务宿主：托管组网内核，安装时提权一次，之后桌面端无需管理员
        "dir": ROOT / "app",
        "pkg": "./cmd/yunremote-mesh",
        "targets": {
            "windows": ("windows", "amd64", "yunremote-mesh.exe"),
        },
    },
    "node": {
        "dir": ROOT / "app",
        "pkg": "./cmd/yunremote-node",
        "targets": {
            "linux": ("linux", "amd64", "yunremote-node-linux-amd64"),
            "windows": ("windows", "amd64", "yunremote-node.exe"),
            "arm64": ("linux", "arm64", "yunremote-node-linux-arm64"),
        },
    },
}


def magic(path: pathlib.Path) -> str:
    head = path.read_bytes()[:4]
    if head == b"\x7fELF":
        return "ELF"
    if head[:2] == b"MZ":
        return "PE"
    return head.hex()


def make_syso(info, goarch, version, env):
    """给 Windows 产物塞图标和版本信息（资源段由 go-winres 生成 rsrc_windows_*.syso）。

    Go 自己不会把 .ico 编进 exe，任务栏、Alt+Tab、文件属性里就只能看到默认图标。
    syso 是构建中间产物，不进仓库（.gitignore 里有 *.syso），每次构建重新生成。
    """
    icon = ROOT / "installer" / "icon.ico"
    if not icon.exists():
        return False
    ver = ".".join((version.split(".") + ["0", "0", "0", "0"])[:4])
    cmd = [GO, "run", "github.com/tc-hib/go-winres@v0.3.3", "simply",
           "--arch", goarch,
           "--icon", str(icon),
           "--manifest", "gui" if info.get("gui") else "cli",
           "--product-name", "雲远程", "--file-description", "雲远程",
           "--original-filename", "yunremote.exe",
           "--product-version", ver, "--file-version", ver,
           "--copyright", "AGPL-3.0 · yunye88"]
    # 生成 syso 的工具本身要在本机跑，不能带 GOOS/GOARCH：带上时 go run 会去执行
    # 交叉编译产物，结果什么都不写出来（踩过这个坑，白折腾一轮）
    env2 = {k: v for k, v in env.items() if k not in ("GOOS", "GOARCH")}
    # syso 必须落在包的源码目录里，go build 才认；落到模块根（app/）等于没写
    pkgdir = info["dir"] / info.get("pkg", ".").lstrip("./")
    r = subprocess.run(cmd, cwd=pkgdir, env=env2, capture_output=True, text=True)
    if r.returncode:
        print(r.stdout[-400:], r.stderr[-400:])
        return False
    return True


def main() -> int:
    args = sys.argv[1:] or ["hub", "id"]
    jobs = []
    for a in args:
        pkg, _, tgt = a.partition(":")
        if pkg not in PACKAGES:
            print(f"未知包: {pkg}（可选 {', '.join(PACKAGES)}）")
            return 2
        for name, spec in PACKAGES[pkg]["targets"].items():
            if tgt in ("", name):
                jobs.append((pkg, name, spec))

    DIST.mkdir(exist_ok=True)
    version = (ROOT / "VERSION").read_text(encoding="utf-8").strip()
    for pkg, name, (goos, goarch, out) in jobs:
        info = PACKAGES[pkg]
        env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="0",
                   PATH=os.path.dirname(GO) + os.pathsep + os.environ.get("PATH", ""),
                   # 国内直连 proxy.golang.org 会超时，go-winres 这类 go run 的工具链就装不下来
                   GOPROXY=os.environ.get("GOPROXY") or "https://goproxy.cn,direct")
        if goos == "windows" and info.get("winres"):
            if not make_syso(info, goarch, version, env):
                print(f"[{pkg}:{name}] 图标资源生成失败（不影响功能，产物将没有自定义图标）")
        ld = "-s -w"
        if info.get("gui") and goos == "windows":
            ld += " -H=windowsgui"
        cmd = [GO, "build", "-trimpath", "-ldflags", ld, "-o", str(DIST / out), info.get("pkg", ".")]
        print(f"[{pkg}:{name}] {goos}/{goarch} -> {out}")
        r = subprocess.run(cmd, cwd=info["dir"], env=env)
        if r.returncode:
            print(f"[{pkg}:{name}] 构建失败")
            return r.returncode
        p = DIST / out
        print(f"[{pkg}:{name}] {p.stat().st_size / 1048576:.2f} MB, 格式 {magic(p)}, 版本 {version}")

    # 5.0 核心模块：桌面端要随包带组网内核与虚拟网卡驱动（默认端与安装器都从这里取）。
    if any(pkg == "desktop" for pkg, _, _ in jobs):
        vend = ROOT / "vendor" / "easytier"
        for name in ("easytier-core.exe", "wintun.dll", "Packet.dll", "WinDivert64.sys"):
            src = vend / name
            if src.exists():
                shutil.copy2(src, DIST / name)
                print(f"[desktop:core] {name} -> dist ({src.stat().st_size / 1048576:.2f} MB)")
            else:
                print(f"[desktop:core] 缺少 vendor/easytier/{name}，桌面端无法入网（仍可走中继）")

        # 5.1 高清画面：被控端靠 ffmpeg 把屏幕交给显卡编码，安装包要带上它。
        # 仓库里不放这个 150 MB 的二进制，构建前跑一次 python tools/fetch_ffmpeg.py。
        ff = ROOT / "vendor" / "ffmpeg"
        if (ff / "ffmpeg.exe").exists():
            dst = DIST / "ffmpeg"
            if dst.exists():
                shutil.rmtree(dst)
            shutil.copytree(ff, dst)
            total = sum(f.stat().st_size for f in dst.iterdir() if f.is_file())
            print(f"[desktop:media] ffmpeg -> dist/ffmpeg ({total / 1048576:.0f} MB)")
        else:
            print("[desktop:media] 缺少 vendor/ffmpeg，高清画面不可用（兼容画面照旧）；"
                  "先跑 python tools/fetch_ffmpeg.py")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
