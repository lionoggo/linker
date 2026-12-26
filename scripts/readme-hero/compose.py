#!/usr/bin/env python3
"""Composes the README hero: the desktop window screenshot and, beside it,
two iPhone screens from the iOS screenshot pipeline (fixture data only) in
a drawn device frame. The phones cover none of the window.

    python3 scripts/readme-hero/compose.py --mac docs/assets/linker-home-en.png \
        --phones ios/build/screenshots/01-home-connected-light.png \
                 ios/build/screenshots/18-data-usage-light.png \
        --out docs/assets/linker-hero-en.webp

The phone PNGs come from `make ios-screenshots` (or the CI ios-screenshots
artifact): 1179 x 2556, iPhone 16 at 3x. The desktop screenshot already has
its window shadow on a transparent background. Needs Pillow.
"""
import argparse

from PIL import Image, ImageDraw, ImageFilter

WIDTH = 2000          # output width at most
MAC_WIDTH = 1640      # the desktop window, before scaling to WIDTH
PHONE_HEIGHT = 1000   # each phone, frame included, before scaling
GAP = 44              # between the window and a phone, and between phones
STAGGER = 70          # the right phone sits this much lower
BEZEL = 0.022         # bezel, as a share of the phone's height
RADIUS = 0.115        # outer corner radius, as a share of the phone's width
FRAME = (28, 28, 30, 255)
EDGE = (88, 88, 94, 255)


def rounded_mask(size, radius):
    m = Image.new("L", size, 0)
    ImageDraw.Draw(m).rounded_rectangle((0, 0, size[0] - 1, size[1] - 1), radius=radius, fill=255)
    return m


def phone(screen_path):
    """A screen in a graphite frame with a thin edge and a Dynamic Island."""
    shot = Image.open(screen_path).convert("RGBA")
    h = PHONE_HEIGHT
    bezel = round(h * BEZEL)
    sh = h - 2 * bezel
    sw = round(shot.width * sh / shot.height)
    w = sw + 2 * bezel
    r = round(w * RADIUS)
    body = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    d = ImageDraw.Draw(body)
    d.rounded_rectangle((0, 0, w - 1, h - 1), radius=r, fill=FRAME, outline=EDGE, width=3)
    screen = shot.resize((sw, sh), Image.LANCZOS)
    body.paste(screen, (bezel, bezel), rounded_mask((sw, sh), r - bezel))
    # Dynamic Island.
    iw, ih = round(sw * 0.31), round(sw * 0.09)
    ix, iy = (w - iw) // 2, bezel + round(sh * 0.014)
    d.rounded_rectangle((ix, iy, ix + iw, iy + ih), radius=ih // 2, fill=(0, 0, 0, 255))
    return body


def with_shadow(img, blur=28, offset=(0, 18), alpha=70):
    """img on a larger transparent canvas with a soft shadow under it."""
    pad = blur * 3
    out = Image.new("RGBA", (img.width + 2 * pad, img.height + 2 * pad), (0, 0, 0, 0))
    shadow = Image.new("RGBA", out.size, (0, 0, 0, 0))
    a = img.split()[3].point(lambda v: v * alpha // 255)
    shadow.paste((10, 10, 11, 255), (pad + offset[0], pad + offset[1]), a)
    out = Image.alpha_composite(out, shadow.filter(ImageFilter.GaussianBlur(blur)))
    out.alpha_composite(img, (pad, pad))
    return out, pad


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--mac", required=True)
    p.add_argument("--phones", nargs=2, required=True, help="the left phone, then the right one")
    p.add_argument("--out", required=True)
    p.add_argument("--quality", type=int, default=86)
    a = p.parse_args()

    mac = Image.open(a.mac).convert("RGBA")
    mac = mac.resize((MAC_WIDTH, round(mac.height * MAC_WIDTH / mac.width)), Image.LANCZOS)
    # The window itself, without its shadow: where the phones may start.
    win = mac.split()[3].point(lambda v: 255 if v > 200 else 0).getbbox()
    left, left_pad = with_shadow(phone(a.phones[0]))
    right, right_pad = with_shadow(phone(a.phones[1]))
    pw = left.width - 2 * left_pad

    # Side by side to the right of the window, covering none of it; the
    # right phone a little lower.
    x1 = win[2] + GAP
    x2 = x1 + pw + GAP
    mid = (win[1] + win[3]) // 2
    y1 = mid - PHONE_HEIGHT // 2 - STAGGER // 2
    y2 = y1 + STAGGER
    top = min(0, y1 - left_pad)
    width = x2 + pw + right_pad
    height = max(mac.height, y2 + PHONE_HEIGHT + right_pad) - top

    canvas = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    canvas.alpha_composite(mac, (0, -top))
    canvas.alpha_composite(left, (x1 - left_pad, y1 - left_pad - top))
    canvas.alpha_composite(right, (x2 - right_pad, y2 - right_pad - top))
    canvas = canvas.crop(canvas.getbbox())
    if canvas.width > WIDTH:
        canvas = canvas.resize((WIDTH, round(canvas.height * WIDTH / canvas.width)), Image.LANCZOS)

    if a.out.endswith(".webp"):
        canvas.save(a.out, "WEBP", quality=a.quality, method=6)
    else:
        canvas.save(a.out, optimize=True)
    print(f"{a.out}: {canvas.width} x {canvas.height}")


if __name__ == "__main__":
    main()
