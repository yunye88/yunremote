#!/usr/bin/env python3
"""编译 Windows 安装包（Inno Setup）。

用法：
    python tools/build_installer.py            # 版本号取自 VERSION
    python tools/build_installer.py 0.4.0      # 指定版本号

前置：
    1. 已装 Inno Setup 6（默认 C:\\Users\\<你>\\AppData\\Local\\Programs\\Inno Setup 6\\ISCC.exe，
       或装在 Program Files 也会自动找到，也可用环境变量 ISCC 指定）
    2. 已跑过 tools/build.py，dist\\ 里有 yunremote-id.exe 与 yunremote-hub.exe

产物：dist\\YunRemote-Setup-<版本>.exe
注意：.iss 里的 [Languages] 用的是英文 Default.isl + [Messages] 中文覆盖，
      因为官方安装包不自带 ChineseSimplified.isl，别改回 compiler:Languages\\ChineseSimplified.isl。
"""

from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ISS = ROOT / "installer" / "installer.iss"


def find_iscc() -> Path:
    for env in ("ISCC",):
        p = os.environ.get(env)
        if p and Path(p).exists():
            return Path(p)
    candidates = [
        Path(os.environ.get("LOCALAPPDATA", "")) / "Programs" / "Inno Setup 6" / "ISCC.exe",
        Path(r"C:\Program Files (x86)\Inno Setup 6\ISCC.exe"),
        Path(r"C:\Program Files\Inno Setup 6\ISCC.exe"),
    ]
    for c in candidates:
        if c.exists():
            return c
    sys.exit("找不到 ISCC.exe：请安装 Inno Setup 6，或设置环境变量 ISCC 指向它")


def read_version() -> str:
    v = (ROOT / "VERSION").read_text(encoding="utf-8").strip()
    if not v:
        sys.exit("VERSION 文件为空")
    return v


def main() -> int:
    version = sys.argv[1] if len(sys.argv) > 1 else read_version()
    for name in ("yunremote-id.exe", "yunremote-hub.exe"):
        if not (ROOT / "dist" / name).exists():
            sys.exit(f"缺少 dist/{name}，先跑 python tools/build.py windows")

    iscc = find_iscc()
    print(f"ISCC     {iscc}")
    print(f"版本     {version}")
    proc = subprocess.run(
        [str(iscc), f"/DMyAppVersion={version}", str(ISS)],
        cwd=str(ROOT),
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    if proc.returncode != 0:
        return proc.returncode
    out = ROOT / "dist" / f"YunRemote-Setup-{version}.exe"
    if not out.exists():
        sys.exit("编译返回成功但没找到产物，检查 .iss 的 OutputDir")
    print(f"产物     {out}  ({out.stat().st_size / 1024 / 1024:.2f} MB)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
