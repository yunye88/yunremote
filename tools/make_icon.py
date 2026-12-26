"""生成雲远程应用图标（icon.ico）—— 云朵标志。

设计：
  · 底：苹果那套连续圆角（超椭圆 n=4.6），160deg 蓝渐变 #3ba2ff → #0a68f0 → #0a4fd0
  · 图：一朵由三个圆 + 圆角底座布尔并集出来的云，不是文字，也不是 WiFi 那种弧线
  · 细节：云身自上而下白 → 淡蓝的体积渐变、左侧高光、底部一圈内阴影、云下一层柔和投影

尺寸与几何都集中在本文件的 SHAPES 里；界面侧栏用的 SVG 由同一个几何打印出来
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

BASE = 1024
C1 = (0x3B, 0xA2, 0xFF)
C2 = (0x0A, 0x68, 0xF0)
C3 = (0x0A, 0x4F, 0xD0)

# 160deg：从左上偏上往右下
DIR = (math.sin(math.radians(160 - 90)), math.cos(math.radians(160 - 90)))

# ---- 云朵几何（相对图标边长的 0..1 归一化坐标）----
# 三个圆 + 一个圆角底座做并集；数值都取到千分位，SVG 与位图共用
# 云整体按 0.92 缩放到留白合适的位置（图标四周要透气，别顶到边上）
_SHAPES_RAW = {
    "circles": [
        (0.330, 0.580, 0.150),   # (cx, cy, r) 左肩：底边 y 与云底相切
        (0.500, 0.445, 0.200),   # 中间大圆（云顶）
        (0.670, 0.580, 0.150),   # 右肩
    ],
    # 方块只负责两肩之间的平底，正好填在两处切点之间，接缝天然是光滑的
    "base": (0.330, 0.620, 0.670, 0.730, 0.000),
}


def _fit(shapes, k=0.92, cx=0.5, cy=0.492):
    def f(x, y):
        return (cx + (x - cx) * k, cy + (y - cy) * k)

    out = {"circles": [], "base": None}
    for x, y, r in shapes["circles"]:
        nx, ny = f(x, y)
        out["circles"].append((round(nx, 4), round(ny, 4), round(r * k, 4)))
    x0, y0, x1, y1, rad = shapes["base"]
    ax0, ay0 = f(x0, y0)
    ax1, ay1 = f(x1, y1)
    out["base"] = (round(ax0, 4), round(ay0, 4), round(ax1, 4), round(ay1, 4), round(rad * k, 4))
    return out


SHAPES = _fit(_SHAPES_RAW)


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


def cloud_mask(s: int) -> Image.Image:
    """三个圆 + 圆角底座的并集，画成 255 的实心蒙版。"""
    m = Image.new("L", (s, s), 0)
    d = ImageDraw.Draw(m)
    for cx, cy, r in SHAPES["circles"]:
        d.ellipse([(cx - r) * s, (cy - r) * s, (cx + r) * s, (cy + r) * s], fill=255)
    x0, y0, x1, y1, rad = SHAPES["base"]
    d.rounded_rectangle([x0 * s, y0 * s, x1 * s, y1 * s], radius=rad * s, fill=255)
    return m


def cloud_layer(s: int) -> Image.Image:
    """带体积感的云：竖向渐变 + 左上高光 + 底部接触阴影 + 云下投影。

    注意别再叠「蒙版位移差集」那种硬边内阴影 —— 云底会出现一条像托盘一样的亮边。
    底部暗部改成按 y 平滑加权的乘算，边缘自然过渡。
    """
    mask = cloud_mask(s)
    box = (s, s)

    # 1) 体积渐变：顶部近白，往下转淡蓝（y 0.62 之后基本到底色）
    top = Image.new("RGBA", box, (255, 255, 255, 255))
    bot = Image.new("RGBA", box, (0xE2, 0xEE, 0xFF, 255))
    ramp = Image.linear_gradient("L").resize((s, s), Image.BILINEAR)  # 0 上 -> 255 下
    ramp = ramp.point(lambda v: min(255, int(max(0.0, (v / 255.0 - 0.22)) / 0.70 * 255)))
    body = Image.composite(bot, top, ramp)
    body.putalpha(mask)

    # 2) 左上高光（很淡，只负责「有光从左上打过来」）
    hl = Image.new("L", box, 0)
    ImageDraw.Draw(hl).ellipse([0.12 * s, 0.14 * s, 0.66 * s, 0.56 * s], fill=118)
    hl = hl.filter(ImageFilter.GaussianBlur(s * 0.055))
    hl = ImageChops.multiply(hl, mask)
    body = Image.composite(Image.new("RGBA", box, (255, 255, 255, 255)), body, hl)

    # 3) 底部接触感：越靠下越暗一点，乘上去而不是盖色
    col = Image.new("L", box, 0)
    cd = ImageDraw.Draw(col)
    cd.rectangle([0, int(s * 0.60), s, s], fill=255)
    col = col.filter(ImageFilter.GaussianBlur(s * 0.070)).point(lambda v: int(v * 0.30))
    col = ImageChops.multiply(col, mask)
    shadow_body = Image.new("RGBA", box, (0x9A, 0xBC, 0xE8, 255))
    body = Image.composite(shadow_body, body, col)

    # 4) 云下的柔和投影（深蓝、向下偏），让云「浮」在渐变上
    sh = ImageChops.offset(mask, 0, int(s * 0.030)).filter(ImageFilter.GaussianBlur(s * 0.038))
    sh = sh.point(lambda v: int(v * 0.38))
    shadow = Image.new("RGBA", box, (0x06, 0x2B, 0x74, 255))
    shadow.putalpha(sh)

    out = Image.new("RGBA", box, (0, 0, 0, 0))
    out.alpha_composite(shadow)
    out.alpha_composite(body)
    return out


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


def svg_mark(pad_units: int = 48) -> str:
    """把同一套几何打印成 48 单位 viewBox 的 SVG（界面侧栏直接用这段）。"""
    u = float(pad_units)
    parts = []
    for cx, cy, r in SHAPES["circles"]:
        parts.append('<circle cx="%g" cy="%g" r="%g"/>' % (round(cx * u, 2), round(cy * u, 2), round(r * u, 2)))
    x0, y0, x1, y1, rad = SHAPES["base"]
    parts.append('<rect x="%g" y="%g" width="%g" height="%g" rx="%g"/>' % (
        round(x0 * u, 2), round(y0 * u, 2), round((x1 - x0) * u, 2), round((y1 - y0) * u, 2), round(rad * u, 2)))
    return (
        '<svg viewBox="0 0 %d %d" aria-hidden="true">'
        '<defs><linearGradient id="cg" x1="0" y1="0" x2="0" y2="1">'
        '<stop offset="0" stop-color="#ffffff"/><stop offset="1" stop-color="#d3e6ff"/>'
        '</linearGradient></defs>'
        '<g fill="url(#cg)">%s</g></svg>' % (pad_units, pad_units, "".join(parts))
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
    OUT_SVG.write_text(svg_mark(48), encoding="utf-8")
    print("icon.ico ->", OUT_ICO, OUT_ICO.stat().st_size, "bytes，尺寸", sizes)
    print("预览 ->", OUT_PNG, "|", ROOT / "dist" / "icon-preview.png")
    print("SVG ->", OUT_SVG)
    print(svg_mark(48))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
