#!/usr/bin/env python3
"""雲远程 一键发版脚本（仅用标准库）。

用法:
    python tools/release.py patch|minor|major "本次改动说明"
    python tools/release.py show

流程: 升版本号 -> 校验工作区 -> 提交 -> 打 tag -> 推送 -> （可选）建 GitHub Release 并上传 dist/ 产物。

环境变量:
    GH_TOKEN   有则自动建 Release 并上传 dist/ 下的安装包；无则只到推送为止。
"""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
VERSION_FILE = ROOT / "VERSION"
REPO = "yunye88/yunremote"


def run(*args: str, check: bool = True) -> str:
    result = subprocess.run(args, cwd=ROOT, capture_output=True, text=True, encoding="utf-8")
    if check and result.returncode != 0:
        sys.exit(f"命令失败: {' '.join(args)}\n{result.stderr.strip()}")
    return result.stdout.strip()


def read_version() -> tuple[int, int, int]:
    text = VERSION_FILE.read_text(encoding="utf-8").strip()
    m = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)", text)
    if not m:
        sys.exit(f"VERSION 格式错误: {text}")
    return int(m.group(1)), int(m.group(2)), int(m.group(3))


def bump(version: tuple[int, int, int], part: str) -> tuple[int, int, int]:
    major, minor, patch = version
    if part == "major":
        return major + 1, 0, 0
    if part == "minor":
        return major, minor + 1, 0
    if part == "patch":
        return major, minor, patch + 1
    sys.exit("版本位只能是 patch / minor / major")


def ensure_clean() -> None:
    if run("git", "status", "--porcelain"):
        sys.exit("工作区有未提交改动，先提交再发版（避免版本号与代码不一致）")


def create_release(tag: str, note: str) -> None:
    token = os.environ.get("GH_TOKEN")
    if not token:
        print("未设置 GH_TOKEN，跳过创建 Release")
        return

    payload = json.dumps({"tag_name": tag, "name": tag, "body": note}).encode()
    req = urllib.request.Request(
        f"https://api.github.com/repos/{REPO}/releases",
        data=payload,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/vnd.github+json",
            "Content-Type": "application/json",
        },
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=60) as resp:
        upload_url = json.load(resp)["upload_url"].split("{")[0]

    dist = ROOT / "dist"
    if not dist.is_dir():
        return
    for artifact in dist.iterdir():
        if not artifact.is_file():
            continue
        name = artifact.name
        req = urllib.request.Request(
            f"{upload_url}?name={name}",
            data=artifact.read_bytes(),
            headers={
                "Authorization": f"Bearer {token}",
                "Content-Type": "application/octet-stream",
            },
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=600) as resp:
            print(f"已上传 {name}: {resp.status}")


def main() -> None:
    if len(sys.argv) < 2 or sys.argv[1] in {"-h", "--help"}:
        print(__doc__)
        return

    if sys.argv[1] == "show":
        print(VERSION_FILE.read_text(encoding="utf-8").strip())
        return

    part = sys.argv[1]
    note = sys.argv[2] if len(sys.argv) > 2 else ""
    ensure_clean()

    old = read_version()
    new = bump(old, part)
    version = ".".join(map(str, new))
    VERSION_FILE.write_text(version + "\n", encoding="utf-8")

    tag = f"v{version}"
    run("git", "add", "VERSION")
    run("git", "commit", "-m", f"release: {tag} {note}".strip())
    run("git", "tag", "-a", tag, "-m", f"{tag} {note}".strip())
    run("git", "push", "origin", "HEAD", "--tags")
    print(f"已发布 {tag}")

    create_release(tag, note or tag)


if __name__ == "__main__":
    main()
