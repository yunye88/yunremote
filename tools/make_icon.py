"""生成雲远程应用图标（icon.ico）—— 云朵标志。

设计（3.0 版，重做）：
  · 底：苹果那套连续圆角（超椭圆 n=4.6），160deg 蓝渐变 #54b8ff → #0a6be8 → #0a56c4（Apple 系统色）
  · 图：**一条三次贝塞尔闭合的云轮廓**（单峰 + 左肩 + 平底圆角），
        不是「三个圆 + 一块底座」拼出来的 —— 那种拼法在 64px 以下是糊成一团的西兰花。
  · 远近：主云之外再放一朵 0.62 倍的小云（远端那台机器），纯白 60% 透明度，
          靠大小与深浅做出「云后面还有一朵」。小云会被自动淡出，不改几何。
  · 体积：云身自上而下白 → 淡蓝的体积渐变、左上高光、底部接触暗部、云下一层柔和投影。

几何都集中在 CLOUD_SEGS / BIG / SMALL 里；界面与 README 用的 SVG 由同一套数据打印
（main() 里会把 <svg> 片段写到 dist/mark.svg），保证桌面图标和界面里是同一朵云。
"""
from __future__ import annotations

import math
from pathlib import Path

from PIL import Image, ImageChops, ImageDraw, ImageFilter

ROOT = Path(__file__).resolve().parent.parent
OUT_ICO = ROOT / "installer" / "icon.ico"
OUT_PNG = ROOT / "dist" / "icon-1024.png"
OUT_SVG = ROOT / "dist" / "mark.svg"

# ---- 配色：Apple 系统色 ----
C1 = (0x54, 0xB8, 0xFF)
C2 = (0x0A, 0x6B, 0xE8)
C3 = (0x0A, 0x56, 0xC4)

# 160deg：从左上偏上往右下
DIR = (math.sin(math.radians(160 - 90)), math.cos(math.radians(160 - 90)))

# ---- 云朵轮廓：单位空间 86.8 × 58，六段三次贝塞尔 + 一条收口直线 ----
CLOUD_SEGS = (
    ((17.0, 58.0), (7.6, 58.0), (0.0, 50.4), (0.0, 41.0)),
    ((0.0, 41.0), (0.0, 32.6), (6.0, 25.6), (14.0, 24.2)),
    ((14.0, 24.2), (16.6, 10.9), (28.2, 0.8), (42.0, 0.8)),
    ((42.0, 0.8), (56.6, 0.8), (69.0, 11.8), (70.8, 25.8)),
    ((70.8, 25.8), (79.8, 26.8), (86.8, 34.4), (86.8, 43.6)),
    ((86.8, 43.6), (86.8, 51.6), (81.0, 58.0), (73.0, 58.0)),
)
CLOUD_BOX = (86.8, 58.0)

# ---- 摆放：相对图标边长的归一化坐标 (dx, dy, 每云单位像素比) ----
BIG = (22 / 240, 96 / 240, 1.50 / 240)
SMALL = (160 / 240, 52 / 240, 0.62 / 240)
SMALL_ALPHA = 153  # 60%

SAMPLES = 96  # 每段贝塞尔的采样点数，够 1024 超采样用


def _cubic(p0, c1, c2, p3, t):
    mt = 1.0 - t
    a = mt * mt * mt
    b = 3.0 * mt * mt * t
    c = 3.0 * mt * t * t
    d = t * t * t
    return (
        a * p0[0] + b * c1[0] + c * c2[0] + d * p3[0],
        a * p0[1] + b * c1[1] + c * c2[1] + d * p3[1],
    )


def cloud_points(place, steps: int = SAMPLES):
    """把贝塞尔云轮廓采样成归一化多边形点列（0..1 图标坐标）。"""
    dx, dy, k = place
    pts = []
    for p0, c1, c2, p3 in CLOUD_SEGS:
        for i in range(steps):
            x, y = _cubic(p0, c1, c2, p3, i / steps)
            pts.append((dx + x * k, dy + y * k))
    return pts


def cloud_mask(s: int, place) -> Image.Image:
    m = Image.new("L", (s, s), 0)
    ImageDraw.Draw(m).polygon([(x * s, y * s) for x, y in cloud_points(place)], fill=255)
    return m


def _volume(mask: Image.Image, s: int) -> Image.Image:
    """云身：竖向渐变 + 左上高光 + 底部接触暗部（不含投影）。"""
    box = (s, s)
    top = Image.new("RGBA", box, (255, 255, 255, 255))
    bot = Image.new("RGBA", box, (0xE2, 0xEE, 0xFF, 255))
    ramp = Image.linear_gradient("L").resize((s, s), Image.BILINEAR)
    ramp = ramp.point(lambda v: min(255, int(max(0.0, (v / 255.0 - 0.22)) / 0.70 * 255)))
    body = Image.composite(bot, top, ramp)
    body.putalpha(mask)

    hl = Image.new("L", box, 0)
    ImageDraw.Draw(hl).ellipse([0.10 * s, 0.02 * s, 0.70 * s, 0.52 * s], fill=112)
    hl = hl.filter(ImageFilter.GaussianBlur(s * 0.055))
    hl = ImageChops.multiply(hl, mask)
    body = Image.composite(Image.new("RGBA", box, (255, 255, 255, 255)), body, hl)

    col = Image.new("L", box, 0)
    ImageDraw.Draw(col).rectangle([0, int(s * 0.62), s, s], fill=255)
    col = col.filter(ImageFilter.GaussianBlur(s * 0.070)).point(lambda v: int(v * 0.28))
    col = ImageChops.multiply(col, mask)
    body = Image.composite(Image.new("RGBA", box, (0x9A, 0xBC, 0xE8, 255)), body, col)
    return body


def cloud_layer(s: int) -> Image.Image:
    out = Image.new("RGBA", (s, s), (0, 0, 0, 0))

    # 1) 远端小云：纯白半透明，先画（在下层）
    small = Image.new("RGBA", (s, s), (255, 255, 255, 255))
    small.putalpha(cloud_mask(s, SMALL).point(lambda v: int(v * SMALL_ALPHA / 255)))
    out.alpha_composite(small)

    # 2) 主云投影：向下偏一点再模糊，让云浮在渐变上
    mask = cloud_mask(s, BIG)
    sh = ImageChops.offset(mask, 0, int(s * 0.030)).filter(ImageFilter.GaussianBlur(s * 0.038))
    sh = sh.point(lambda v: int(v * 0.38))
    shadow = Image.new("RGBA", (s, s), (0x06, 0x2B, 0x74, 255))
    shadow.putalpha(sh)
    out.alpha_composite(shadow)

    # 3) 主云本体
    out.alpha_composite(_volume(mask, s))
    return out


def lerp(a, b, t):
    return tuple(round(a[i] + (b[i] - a[i]) * t) for i in range(3))


def gradient(size: int) -> Image.Image:
    img = Image.new("RGB", (size, size))
    px = img.load()
    dx, dy = DIR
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
    """超椭圆遮罩，苹果那种连续圆角。"""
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


def render(size: int) -> Image.Image:
    big = 8 if size <= 48 else 4  # 小尺寸多超采样，边缘才不糊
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

    grad.alpha_composite(cloud_layer(s))

    mask = squircle_mask(s)
    grad.putalpha(mask)
    return grad.resize((size, size), Image.LANCZOS)


def svg_mark(pad_units: int = 78) -> str:
    """把同一套几何打印成 SVG（界面/README 直接用这段）。"""
    u = float(pad_units)
    d = "M" + " L".join(
        []  # 占位，真正的路径在下面拼
    )
    segs = []
    for p0, c1, c2, p3 in CLOUD_SEGS:
        segs.append("C%g %g %g %g %g %g" % (c1[0], c1[1], c2[0], c2[1], p3[0], p3[1]))
    d = "M%g %g%sZ" % (CLOUD_SEGS[0][0][0], CLOUD_SEGS[0][0][1], "".join(segs))
    bw, bh = CLOUD_BOX
    w = int(round(u * (SMALL[0] + bw * SMALL[2])))
    h = int(round(u * (BIG[1] + bh * BIG[2])))
    return (
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" aria-hidden="true">'
        '<defs><linearGradient id="cg" gradientUnits="userSpaceOnUse" x1="0" y1="0" x2="0" y2="%d">'
        '<stop offset="0" stop-color="#5ac8fa"/><stop offset="1" stop-color="#0057d9"/></linearGradient>'
        '<path id="cl" d="%s"/></defs>'
        '<use href="#cl" fill="url(#cg)" transform="translate(%g,%g) scale(%g)"/>'
        '<use href="#cl" fill="url(#cg)" fill-opacity="0.82" transform="translate(%g,%g) scale(%g)"/>'
        "</svg>" % (w, h, h,
                    d,
                    BIG[0] * u, BIG[1] * u, BIG[2] * u,
                    SMALL[0] * u, SMALL[1] * u, SMALL[2] * u)
    )


def main() -> int:
    sizes = [16, 24, 32, 48, 64, 128, 256]
    frames = [render(x) for x in sizes]
    frames[-1].save(OUT_ICO, format="ICO", sizes=[(x, x) for x in sizes],
                    append_images=frames[:-1])
    OUT_PNG.parent.mkdir(exist_ok=True)
    big = render(1024)
    big.save(OUT_PNG)
    # 并排预览：256/128/48/32/24/16，白底一层，方便肉眼检查小尺寸
    strip = Image.new("RGBA", (560, 300), (255, 255, 255, 255))
    x = 12
    for sz in (256, 128, 48, 32, 24, 16):
        im = render(sz)
        strip.alpha_composite(im, (x, 20 + (256 - sz) // 2))
        x += sz + 14
    strip.save(ROOT / "dist" / "icon-preview.png")
    OUT_SVG.write_text(svg_mark(78), encoding="utf-8")
    print("icon.ico ->", OUT_ICO, OUT_ICO.stat().st_size, "bytes，尺寸", sizes)
    print("预览 ->", OUT_PNG, "|", ROOT / "dist" / "icon-preview.png")
    print("SVG ->", OUT_SVG)
    print(svg_mark(78))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
