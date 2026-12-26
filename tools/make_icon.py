"""生成雲远程应用图标（icon.ico）。

用处：安装包 SetupIconFile、快捷方式 IconFilename、卸载程序图标都指向 installer/icon.ico。
所以只要改这里，重打安装包后桌面图标就跟着变。

设计取的是界面里那个「雲」方块的同一套色：linear-gradient(160deg,#3ba2ff,#0a68f0 55%,#0a4fd0)，
外形用苹果那套连续圆角（超椭圆 n=4.6），不用普通圆角矩形——普通圆角在小尺寸下看着发方。
"""
from __future__ import annotations

import math
from pathlib import Path

from PIL import Image, ImageDraw, ImageFilter

ROOT = Path(__file__).resolve().parent.parent
OUT_ICO = ROOT / "installer" / "icon.ico"
OUT_PNG = ROOT / "dist" / "icon-1024.png"

BASE = 1024
C1 = (0x3B, 0xA2, 0xFF)
C2 = (0x0A, 0x68, 0xF0)
C3 = (0x0A, 0x4F, 0xD0)

# 160deg：从左上偏上往右下
DIR = (math.sin(math.radians(160 - 90)), math.cos(math.radians(160 - 90)))


def lerp(a, b, t):
    return tuple(round(a[i] + (b[i] - a[i]) * t) for i in range(3))


def gradient(size: int) -> Image.Image:
    img = Image.new("RGB", (size, size))
    px = img.load()
    dx, dy = DIR
    # 归一化到 [-1,1]
    proj = []
    for y in range(size):
        for x in range(size):
            proj.append((x / (size - 1) - 0.5) * dx + (y / (size - 1) - 0.5) * dy)
    lo, hi = min(proj), max(proj)
    i = 0
    for y in range(size):
        for x in range(size):
            t = (proj[i] - lo) / (hi - lo)
            i += 1
            if t < 0.55:
                c = lerp(C1, C2, t / 0.55)
            else:
                c = lerp(C2, C3, (t - 0.55) / 0.45)
            px[x, y] = c
    return img


def squircle_mask(size: int, n: float = 4.6, inset: float = 0.0) -> Image.Image:
    """超椭圆遮罩，苹果那种连续圆角。inset 是留白比例（iOS 图标会留一点边距，桌面图标不需要）。"""
    m = Image.new("L", (size * 2, size * 2), 0)
    d = ImageDraw.Draw(m)
    r = (0.5 - inset) * size * 2
    cx = cy = size
    step = 0.4
    a = 0.0
    pts = []
    while a <= 2 * math.pi + step:
        ct, st = math.cos(a), math.sin(a)
        x = math.copysign(abs(ct) ** (2 / n), ct) * r
        y = math.copysign(abs(st) ** (2 / n), st) * r
        pts.append((cx + x, cy + y))
        a += step / 100
    d.polygon(pts, fill=255)
    return m.resize((size, size), Image.LANCZOS)


def pick_font(size: int) -> ImageFont.FreeTypeFont:
    for p in FONT_CANDIDATES:
        if Path(p).exists():
            return ImageFont.truetype(p, size)
    raise SystemExit("找不到中文字体，无法生成图标")


def render(size: int) -> Image.Image:
    big = 4  # 超采样，边缘才干净
    s = size * big
    grad = gradient(s).convert("RGBA")

    # 顶部一层柔光，别让整块蓝太平
    gloss = Image.new("L", (s, s), 0)
    gd = ImageDraw.Draw(gloss)
    gd.ellipse((-s * 0.35, -s * 0.95, s * 1.35, s * 0.62), fill=46)
    gloss = gloss.filter(ImageFilter.GaussianBlur(s * 0.03))
    grad = Image.composite(Image.new("RGBA", (s, s), (255, 255, 255, 255)), grad, gloss)

    # 底部压一点暗，立体感来自光而不是描边
    shade = Image.new("L", (s, s), 0)
    sd = ImageDraw.Draw(shade)
    sd.ellipse((-s * 0.25, s * 0.55, s * 1.25, s * 1.5), fill=40)
    shade = shade.filter(ImageFilter.GaussianBlur(s * 0.05))
    grad = Image.composite(Image.new("RGBA", (s, s), (0, 0, 30, 255)), grad, shade)

    # 图形标志：一条斜向连线，两端各一个圆点（近端小而远端点大）
    # —— 不用文字，16px 下也还认得出是两个点连起来，缩到托盘图标不糊
    grad.alpha_composite(draw_mark(s, scale=1.12 if size <= 24 else 1.0))

    mask = squircle_mask(s)
    grad.putalpha(mask)
    return grad.resize((size, size), Image.LANCZOS)


# 标志的几何比例，和界面里的内联 SVG（index.html 的 .logo svg）保持一致：
# 一个实心点 + 两道同心圆弧（向东北方向散开）= 「从这里发出去」，
# 小尺寸下就是「点 + 弧」，比文字和细线条都扛得住缩放。
MARK_CENTER = (0.375, 0.625, 0.108)   # 圆点 圆心x, 圆心y, 半径
MARK_ARCS = (0.225, 0.345)          # 两道弧的半径
MARK_STROKE = 0.088                 # 弧的线宽


def draw_mark(s: int, color=(255, 255, 255, 255), scale: float = 1.0) -> Image.Image:
    layer = Image.new("RGBA", (s, s), (0, 0, 0, 0))
    d = ImageDraw.Draw(layer)
    cx0, cy0, r0 = MARK_CENTER
    cx = ((cx0 - 0.5) * scale + 0.5) * s
    cy = ((cy0 - 0.5) * scale + 0.5) * s
    rr = r0 * scale * s
    d.ellipse([cx - rr, cy - rr, cx + rr, cy + rr], fill=color)
    w = max(1, round(MARK_STROKE * scale * s))
    for r in MARK_ARCS:
        rad = r * scale * s
        d.arc([cx - rad, cy - rad, cx + rad, cy + rad], start=-90, end=0, fill=color, width=w)
    return layer


def main() -> int:
    sizes = [16, 24, 32, 48, 64, 128, 256]
    frames = [render(x) for x in sizes]
    frames[-1].save(OUT_ICO, format="ICO", sizes=[(x, x) for x in sizes],
                    append_images=frames[:-1])
    OUT_PNG.parent.mkdir(exist_ok=True)
    render(1024).save(OUT_PNG)
    print("icon.ico ->", OUT_ICO, OUT_ICO.stat().st_size, "bytes，尺寸", sizes)
    print("预览 ->", OUT_PNG)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
