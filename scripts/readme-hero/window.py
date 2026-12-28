#!/usr/bin/env python3
"""Draws a desktop window around a page screenshot: rounded corners, a
hairline edge and a soft shadow, on a transparent 2560 x 1880 canvas with
the window at (82, 82), like the app's window in docs/assets.

    python3 scripts/readme-hero/window.py page.png window.png
"""
import sys

from PIL import Image, ImageDraw, ImageFilter

CANVAS = (2560, 1880)
AT = (82, 82)
RADIUS = 24


def main(src, out):
    page = Image.open(src).convert("RGBA")
    w, h = page.size
    mask = Image.new("L", (w, h), 0)
    ImageDraw.Draw(mask).rounded_rectangle((0, 0, w - 1, h - 1), radius=RADIUS, fill=255)
    window = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    window.paste(page, (0, 0), mask)
    edge = Image.new("RGBA", (w, h), (0, 0, 0, 0))
    ImageDraw.Draw(edge).rounded_rectangle((0, 0, w - 1, h - 1), radius=RADIUS, outline=(0, 0, 0, 40), width=2)
    window.alpha_composite(edge)

    canvas = Image.new("RGBA", CANVAS, (0, 0, 0, 0))
    shadow = Image.new("RGBA", CANVAS, (0, 0, 0, 0))
    shadow.paste((0, 0, 0, 90), (AT[0], AT[1] + 16), mask)
    canvas = Image.alpha_composite(canvas, shadow.filter(ImageFilter.GaussianBlur(30)))
    canvas.alpha_composite(window, AT)
    canvas.save(out, optimize=True)
    print(f"{out}: {canvas.width} x {canvas.height}")


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2])
