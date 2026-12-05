#!/usr/bin/env python3
"""Generate the Collie launcher icon with the selected bottom-right brand badge.

The launcher icon must stay visually distinct from the Collie Chrome PWA installed on the same
phone (both used the plain wolf mark). This script composites the chosen badge — a white ringed
brand-blue circle containing a white paw print — onto the existing nodpi wolf icon.

The SuperX island card and notification small icon keep using the plain ``ic_collie`` resource;
only ``AndroidManifest.xml``'s ``android:icon`` points at the generated ``ic_collie_badge``.

Run with Pillow available, e.g.::

    uv run --with Pillow python scripts/generate_launcher_badge.py

The geometry below is authored in the 192x192 coordinate space of the shipped source icon and is
scaled linearly for other ``--size`` values.
"""

from __future__ import annotations

import argparse
from pathlib import Path

from PIL import Image, ImageDraw

# Collie brand blue (#1D4ED8), matching VivoSuperX.CAPSULE_BACKGROUND / BUTTON_COLORS[0].
BRAND = (29, 78, 216, 255)
WHITE = (255, 255, 255, 255)
GRAY_LINE = (210, 210, 216, 255)

BASE_SIZE = 192

# Badge circle centre/radius in the 192x192 canvas.
BADGE_CX = 156
BADGE_CY = 156
BADGE_R = 27
RING_WIDTH = 3
# The blue fill is inset by this many pixels inside the white disc.
BLUE_INSET = 3

# Paw main pad ellipse bounds relative to the badge centre: (x0, y0, x1, y1).
PAW_PAD = (-11, 1, 11, 17)
# Four toe ellipses: (offset_x, offset_y, radius).
PAW_TOES = [(-13, -7, 5), (-5, -13, 5), (5, -13, 5), (13, -7, 5)]


def draw_badge(icon: Image.Image, scale: float) -> Image.Image:
    """Return ``icon`` with the option-D badge composited at the scaled geometry."""
    canvas = icon.convert("RGBA")
    draw = ImageDraw.Draw(canvas)

    cx = BADGE_CX * scale
    cy = BADGE_CY * scale
    r = BADGE_R * scale
    ring = RING_WIDTH * scale
    inset = BLUE_INSET * scale

    def ellipse(box: tuple[float, float, float, float], fill: tuple[int, int, int, int]) -> None:
        draw.ellipse(box, fill=fill)

    # Outer gray rim, then the white disc (the ring is the annulus between them).
    ellipse((cx - r - ring, cy - r - ring, cx + r + ring, cy + r + ring), GRAY_LINE)
    ellipse((cx - r, cy - r, cx + r, cy + r), WHITE)
    # Brand-blue inner disc.
    ellipse((cx - r + inset, cy - r + inset, cx + r - inset, cy + r - inset), BRAND)

    # White paw: one main pad plus four toes, all positioned relative to the badge centre.
    px0, py0, px1, py1 = PAW_PAD
    ellipse(
        (cx + px0 * scale, cy + py0 * scale, cx + px1 * scale, cy + py1 * scale),
        WHITE,
    )
    for tx, ty, tr in PAW_TOES:
        toe_r = tr * scale
        ellipse(
            (
                cx + tx * scale - toe_r,
                cy + ty * scale - toe_r,
                cx + tx * scale + toe_r,
                cy + ty * scale + toe_r,
            ),
            WHITE,
        )
    return canvas


def default_source() -> Path:
    return Path(__file__).resolve().parent.parent / "app/src/main/res/mipmap-nodpi/ic_collie.png"


def default_output() -> Path:
    return Path(__file__).resolve().parent.parent / "app/src/main/res/mipmap-nodpi/ic_collie_badge.png"


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Composite the Collie brand paw badge onto the launcher icon.",
    )
    parser.add_argument(
        "--source",
        type=Path,
        default=default_source(),
        help="Plain wolf icon PNG (default: app/src/main/res/mipmap-nodpi/ic_collie.png).",
    )
    parser.add_argument(
        "--output",
        type=Path,
        default=default_output(),
        help="Badged icon PNG path (default: mipmap-nodpi/ic_collie_badge.png).",
    )
    parser.add_argument(
        "--size",
        type=int,
        default=BASE_SIZE,
        help=f"Output canvas size in pixels; geometry scales from the {BASE_SIZE}px design (default: {BASE_SIZE}).",
    )
    return parser.parse_args()


def main() -> None:
    args = parse_args()
    source = Image.open(args.source).convert("RGBA")
    if args.size != BASE_SIZE and source.size != (args.size, args.size):
        source = source.resize((args.size, args.size), Image.LANCZOS)
    scale = args.size / BASE_SIZE
    badged = draw_badge(source, scale)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    badged.save(args.output)
    print(f"wrote {args.output} ({badged.size[0]}x{badged.size[1]})")


if __name__ == "__main__":
    main()
