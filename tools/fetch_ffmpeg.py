#!/usr/bin/env python3
"""准备高清画面用的 ffmpeg。

为什么不在仓库里放一个 180 MB 的 ffmpeg：克隆和推送都会被它拖死。
但被控端要真的把屏幕压成 H.265/H.264，就得有一个带 nvenc/qsv/amf 的 ffmpeg。

这里做的事：下载 BtbN 的 win64 gpl-shared 7.1 构建，把 bin 下的 ffmpeg.exe 与
全部 DLL 摊平到 vendor/ffmpeg/，构建脚本再把它塞进安装包。

用法：
    python tools/fetch_ffmpeg.py                 # 没有就下载
    python tools/fetch_ffmpeg.py --force         # 重新下载
    python tools/fetch_ffmpeg.py --zip D:\\x.zip  # 用本地已下载的压缩包

产物：vendor/ffmpeg/ffmpeg.exe + avcodec-*.dll 等
"""

from __future__ import annotations

import argparse
import io
import os
import shutil
import sys
import urllib.request
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DEST = ROOT / "vendor" / "ffmpeg"

# 为什么钉 7.1 而不是最新的 master：master 的 nvenc 头要求 NVENC API 13.1（驱动 610+），
# 1050 Ti 上 576.02 驱动只有 13.0，一开编码器就报 "Driver does not support ..."。
# 7.1 的 nvenc 头是 13.0，正好能用。
CANDIDATES = [
    "https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-06-30-13-34/"
    "ffmpeg-n7.1.5-1-g7d0e842004-win64-gpl-shared-7.1.zip",
    "https://gh-proxy.com/https://github.com/BtbN/FFmpeg-Builds/releases/download/"
    "autobuild-2026-06-30-13-34/ffmpeg-n7.1.5-1-g7d0e842004-win64-gpl-shared-7.1.zip",
]


def have() -> bool:
    return (DEST / "ffmpeg.exe").exists() and any(DEST.glob("avcodec-*.dll"))


def download(urls: list[str]) -> bytes:
    last = None
    for u in urls:
        try:
            print(f"下载 {u}")
            req = urllib.request.Request(u, headers={"User-Agent": "yunremote-build"})
            with urllib.request.urlopen(req, timeout=600) as r:
                data = r.read()
            print(f"  收到 {len(data) / 1048576:.1f} MB")
            return data
        except Exception as e:  # noqa: BLE001 - 换下一个源
            print(f"  失败：{e}")
            last = e
    raise SystemExit(f"下载失败（{last}）\n可以手动下载 zip 后：python tools/fetch_ffmpeg.py --zip <路径>")


def unpack(zf: zipfile.ZipFile) -> int:
    DEST.mkdir(parents=True, exist_ok=True)
    n = 0
    for info in zf.infolist():
        name = info.filename.replace("\\", "/")
        if "/bin/" not in name:
            continue
        base = name.rsplit("/", 1)[-1]
        if not (base.endswith(".exe") or base.endswith(".dll")):
            continue
        with zf.open(info) as src, open(DEST / base, "wb") as dst:
            shutil.copyfileobj(src, dst)
        n += 1
    return n


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--force", action="store_true", help="已有也重新准备")
    ap.add_argument("--zip", default="", help="本地 ffmpeg 压缩包路径")
    a = ap.parse_args()

    if have() and not a.force and not a.zip:
        exe = DEST / "ffmpeg.exe"
        total = sum(f.stat().st_size for f in DEST.glob("*.dll")) + exe.stat().st_size
        print(f"已有 vendor/ffmpeg（{total / 1048576:.0f} MB），跳过")
        return 0

    if a.zip:
        raw = Path(a.zip).read_bytes()
    else:
        raw = download(CANDIDATES)

    zf = zipfile.ZipFile(io.BytesIO(raw))
    n = unpack(zf)
    if n == 0:
        raise SystemExit("压缩包里没找到 bin/*.exe 与 *.dll，检查下载的文件对不对")
    exe = DEST / "ffmpeg.exe"
    total = sum(f.stat().st_size for f in DEST.glob("*.dll")) + exe.stat().st_size
    print(f"vendor/ffmpeg 就绪：{n} 个文件 / {total / 1048576:.0f} MB")
    print(f"  {exe}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
