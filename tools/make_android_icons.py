"""生成安卓端图标资源：普通图标（蓝底云朵）+ 自适应图标前景（透明云朵）+ 应用内 logo。

几何与 installer/icon.ico、界面 SVG 同源，全部来自 tools/make_icon.py 的 CLOUD_SEGS / BIG / SMALL，
所以桌面图标、界面品牌区、手机桌面图标是同一朵云。
"""
import pathlib
import sys

from PIL import Image

sys.path.insert(0, str(pathlib.Path(__file__).resolve().parent))
import make_icon as mk  # noqa: E402

ROOT = pathlib.Path(__file__).resolve().parent.parent
RES = ROOT / "android" / "res"
DIST = ROOT / "dist"


def cloud_canvas(size: int, scale: float = 1.0, canvas_ratio: float = 1.0) -> Image.Image:
    """透明底云朵，scale 控制云占画布比例，用于自适应图标前景留白。"""
    big = 4 if size > 64 else 8
    s = size * big
    c = mk.cloud_layer(int(s * canvas_ratio))
    if scale != 1.0:
        n = int(c.width * scale)
        small = c.resize((n, n), Image.LANCZOS)
        c = Image.new("RGBA", (s, s), (0, 0, 0, 0))
        c.alpha_composite(small, ((s - n) // 2, (s - n) // 2))
    return c.resize((size, size), Image.LANCZOS)


def main() -> int:
    RES.mkdir(parents=True, exist_ok=True)
    DIST.mkdir(parents=True, exist_ok=True)

    # 1) 普通启动图标：蓝底圆角 + 云（和 Windows 的 icon.ico 同一套渲染）
    dens = {"mdpi": 48, "hdpi": 72, "xhdpi": 96, "xxhdpi": 144, "xxxhdpi": 192}
    for name, px in dens.items():
        d = RES / f"mipmap-{name}"
        d.mkdir(parents=True, exist_ok=True)
        img = mk.render(px)
        img.save(d / "ic_launcher.png")
        img.save(d / "ic_launcher_round.png")
        print(f"mipmap-{name}/ic_launcher.png {px}px")

    # 2) 自适应图标前景：108dp 画布，云占 62%，居中（安全区 72dp 内）
    fg_size = 432  # 108dp @ xxxhdpi
    fg = cloud_canvas(fg_size, scale=0.62)
    (RES / "mipmap-xxxhdpi").mkdir(parents=True, exist_ok=True)
    fg.save(RES / "mipmap-xxxhdpi" / "ic_launcher_fg.png")
    fg.save(DIST / "android-fg.png")
    print(f"mipmap-xxxhdpi/ic_launcher_fg.png {fg_size}px")

    # 3) 应用内品牌区 logo（透明底，1:1 原比例）
    (RES / "drawable-xxxhdpi").mkdir(parents=True, exist_ok=True)
    logo = cloud_canvas(288, scale=0.98)
    logo.save(RES / "drawable-xxxhdpi" / "ic_logo.png")
    logo.save(DIST / "cloud-only-512.png")
    print("drawable-xxxhdpi/ic_logo.png 288px")

    # 4) 预览拼图：48 / 96 / 192 / 自适应前景
    tiles = [mk.render(192), mk.render(96), mk.render(48), fg]
    w = sum(t.width for t in tiles) + 30 * (len(tiles) + 1)
    h = max(t.height for t in tiles) + 60
    strip = Image.new("RGBA", (w, h), (11, 13, 17, 255))
    x = 30
    for t in tiles:
        strip.alpha_composite(t, (x, 30))
        x += t.width + 30
    strip.save(DIST / "android-icons.png")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
