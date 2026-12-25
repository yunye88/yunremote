#!/usr/bin/env python3
"""雲远程构建脚本：一次产出三端面板二进制，避免再犯「在 Windows 上直接 go build 得到 PE」的错。

用法:
    python tools/build.py            # 全部目标
    python tools/build.py linux      # 只出飞牛用
"""
import os
import pathlib
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
HUB = ROOT / "hub"
DIST = ROOT / "dist"
GO = os.environ.get("GO_BIN", r"C:\Tools\go\bin\go.exe")

TARGETS = {
    "linux":   ("linux", "amd64", "yunremote-hub-linux-amd64"),
    "windows": ("windows", "amd64", "yunremote-hub.exe"),
    "arm64":   ("linux", "arm64", "yunremote-hub-linux-arm64"),
}


def check_magic(path: pathlib.Path) -> str:
    head = path.read_bytes()[:4]
    if head == b"\x7fELF":
        return "ELF"
    if head[:2] == b"MZ":
        return "PE"
    return head.hex()


def main() -> int:
    want = sys.argv[1:] or list(TARGETS)
    DIST.mkdir(exist_ok=True)
    version = (ROOT / "VERSION").read_text(encoding="utf-8").strip()
    for name in want:
        if name not in TARGETS:
            print(f"未知目标: {name}（可选 {', '.join(TARGETS)}）")
            return 2
        goos, goarch, out = TARGETS[name]
        env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="0",
                   PATH=os.path.dirname(GO) + os.pathsep + os.environ.get("PATH", ""))
        cmd = [GO, "build", "-trimpath", "-ldflags", "-s -w", "-o", str(DIST / out), "."]
        print(f"[{name}] {goos}/{goarch} -> {out}")
        r = subprocess.run(cmd, cwd=HUB, env=env)
        if r.returncode:
            print(f"[{name}] 构建失败")
            return r.returncode
        p = DIST / out
        print(f"[{name}] {p.stat().st_size/1048576:.2f} MB, 格式 {check_magic(p)}, 版本 {version}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
