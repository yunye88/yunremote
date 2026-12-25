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


# 安装向导里的许可页：中文说明在前，AGPL 英文原文在后。
# Inno 读含中文的 txt 需要 UTF-8 BOM，否则向导里会显示成乱码。
LICENSE_PAGE_HEAD = """雲远程（yunremote）许可说明
================================================================

本软件以 GNU Affero 通用公共许可证第 3 版（AGPL-3.0）发布。
下面先用中文说明你必须知道的事，后半部分是 AGPL-3.0 英文原文（具有法律效力的文本）。

一、你可以做什么
  1. 自由使用、复制、修改本软件，包括用于商业环境。
  2. 自由分发你取得的副本或你修改后的版本。

二、你必须做什么
  1. 分发时保留本许可证、版权声明，并注明你改动了哪些文件、改动日期。
  2. 你分发的版本整体仍然按 AGPL-3.0 授权，不能改成闭源许可。
  3. 通过网络向他人提供本软件的功能（本软件属于网络服务型软件），
     必须同时向使用者提供对应的完整源代码。
  4. 修改后的版本继续保留原作者署名，不得使用上游项目的商标冒充自己。

三、我们不保证什么
  本软件按「现状」提供，不附带任何明示或默示担保。远程控制与内网穿透涉及
  网络与设备安全，请自行评估风险，生产环境请做好备份与访问控制。

四、来源说明
  本项目的网络传输思路参考 RustDesk（AGPL-3.0，https://github.com/rustdesk/rustdesk）
  的公开实现，具体上游提交与子模块版本记录在仓库 NOTICE 文件中。
  本项目与 RustDesk 官方无隶属关系，也不代表 RustDesk 项目。

项目地址：https://github.com/yunye88/yunremote


================================================================
以下为 GNU Affero 通用公共许可证第 3 版英文原文
================================================================

"""


def write_license_page() -> Path:
    """生成安装向导用的中文许可页（中文说明 + AGPL 原文），UTF-8 BOM。"""
    original = (ROOT / "LICENCE").read_text(encoding="utf-8", errors="replace")
    out = ROOT / "installer" / "LICENSE-page.txt"
    text = LICENSE_PAGE_HEAD + original
    out.write_text(text, encoding="utf-8-sig", newline="\r\n")
    print(f"许可页   {out}  ({out.stat().st_size / 1024:.1f} KB)")
    return out


def main() -> int:
    version = sys.argv[1] if len(sys.argv) > 1 else read_version()
    for name in ("yunremote-id.exe", "yunremote-hub.exe"):
        if not (ROOT / "dist" / name).exists():
            sys.exit(f"缺少 dist/{name}，先跑 python tools/build.py windows")

    write_license_page()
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
