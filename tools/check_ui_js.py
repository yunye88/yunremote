#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""检查界面里内嵌的 <script> 是否有语法错误。

界面是一个单文件 index.html，脚本出错只会表现为「页面某块不动」，
在浏览器里很难看出是哪一段写坏了。这个脚本把每个 <script> 抽出来
交给 node --check，改完界面先跑一遍，比开浏览器点半天快。
"""

import os
import pathlib
import re
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[1]
HTML = ROOT / "app" / "internal" / "ui" / "web" / "index.html"


def main() -> int:
    if not HTML.exists():
        print(f"找不到界面文件：{HTML}")
        return 2
    text = HTML.read_text(encoding="utf-8")
    blocks = re.findall(r"<script>([\s\S]*?)</script>", text)
    print(f"脚本块 {len(blocks)} 个，共 {sum(len(b) for b in blocks)} 字符")

    ok = True
    for i, body in enumerate(blocks):
        if not body.strip():
            continue
        f = os.path.join(tempfile.gettempdir(), f"yr_js_{i}.js")
        with open(f, "w", encoding="utf-8") as fh:
            fh.write(body)
        r = subprocess.run(["node", "--check", f], capture_output=True, text=True)
        if r.returncode != 0:
            ok = False
            print(f"[{i}] 语法错误：\n{(r.stderr or '').strip()[:800]}")
        else:
            print(f"[{i}] ok")

    print("全部通过" if ok else "有语法错误")
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main())
