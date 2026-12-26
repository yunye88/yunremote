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
        "targets": {
            "windows": ("windows", "amd64", "yunremote-desktop.exe"),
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
                   PATH=os.path.dirname(GO) + os.pathsep + os.environ.get("PATH", ""))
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
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
