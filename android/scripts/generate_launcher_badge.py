#!/usr/bin/env python3
"""Generate the Collie launcher icon assets.

The launcher icon must stay visually distinct from the Collie Chrome PWA
installed on the same phone (both used the plain wolf mark). The badge is a
white ringed brand-blue circle containing a white paw print.

Two targets share the same badge geometry:

- ``badge`` (default): the source wolf plate composited with the badge at the
  full-bleed 192x192 geometry. This is the legacy ``mipmap-nodpi`` PNG kept as
  the pre-API-26 fallback and referenced directly by older launchers.
- ``foreground``: a transparent 432x432 adaptive-icon foreground. The wolf
  line art is extracted from the white plate (plate and drop shadow removed)
  and the wolf plus badge are re-laid inside the 108dp adaptive safe zone, so
  launchers apply their own rounded-square mask instead of wrapping the legacy
  bitmap in a circle (the OriginOS double-shape compatibility issue).

``mipmap-anydpi-v26/ic_collie_badge.xml`` pairs the white background with this
foreground; ``AndroidManifest.xml``'s ``android:icon`` stays
``@mipmap/ic_collie_badge``. The SuperX island card and notification small
icon keep using the plain ``ic_collie`` resource.

Run with Pillow available, e.g.::

    uv run --with Pillow python scripts/generate_launcher_badge.py --target both

Geometry is authored in the 192x192 design space and scaled linearly for
other output sizes.
"""

from __future__ import annotations

import argparse
from pathlib import Path

from PIL import Image, ImageDraw

# Collie brand blue (#1D4ED8), matching VivoSuperX.CAPSULE_BACKGROUND / BUTTON_COLORS[0].
BRAND = (29, 78, 216, 255)
WHITE = (255, 255, 255, 255)
INK = (17, 17, 17, 255)
GRAY_LINE = (210, 210, 216, 255)

BASE_SIZE = 192

# Legacy full-bleed badge geometry in the 192x192 canvas.
BADGE_CX = 156
BADGE_CY = 156
BADGE_R = 27
RING_WIDTH = 3
# The blue fill is inset by this many pixels inside the white disc.
BLUE_INSET = 3

# Paw main pad ellipse bounds relative to the badge centre: (x0, y0, x1, y1).
PAW_PAD = (-11, 1, 11, 17)
# Four toe ellipses: (offset_x, offset_y, radius), authored for BADGE_R.
PAW_TOES = [(-13, -7, 5), (-5, -13, 5), (5, -13, 5), (13, -7, 5)]

# Adaptive foreground layout in the 192 design space (one design px =
# 108/192 dp = 0.5625dp). The foreground ships as a 432x432 PNG in
# mipmap-xxxhdpi (108dp at 4x) so density mapping is exact. The badge's
# outermost pixel must stay inside the 66dp-diameter safe circle (radius
# 33dp = 58.7 design px from the canvas centre) guaranteed by every launcher
# mask. The earlier (134,134) / r19 layout reached ~42.6dp at its farthest
# point and its badge ring was clipped by both OriginOS and HyperOS circle
# masks; (122,122) / r15 with a 3px ring puts the farthest point at ~30.8dp.
ADAPTIVE_FOREGROUND_SIZE = 432  # 108dp at xxxhdpi (4x)
WOLF_TARGET_HEIGHT = 92  # design px (~52dp), scaled down from the 112px ink bbox
WOLF_CENTER = (84, 82)  # design-space centre, nudged up-left to free the badge corner
ADAPT_BADGE_CX = 122
ADAPT_BADGE_CY = 122
ADAPT_BADGE_R = 15
ADAPT_RING_WIDTH = 3
ADAPT_BLUE_INSET = 3

# Luminance window mapping source pixels to wolf-ink coverage.
INK_LUM_SOLID = 35.0  # at/below this luminance the stroke is fully opaque
INK_LUM_CLEAR = 245.0  # at/above this luminance the white plate is fully clear


def draw_badge(
    canvas: Image.Image,
    *,
    cx: float,
    cy: float,
    r: float,
    ring: float,
    inset: float,
) -> Image.Image:
    """Draw the option-D badge at explicit canvas-pixel geometry.

    Paw proportions scale with ``r / BADGE_R`` so the paw stays proportional
    when the badge is shrunk into the adaptive safe zone.
    """
    draw = ImageDraw.Draw(canvas)
    paw_scale = r / BADGE_R

    def ellipse(box: tuple[float, float, float, float], fill: tuple[int, int, int, int]) -> None:
        draw.ellipse(box, fill=fill)

    # Outer gray rim, then the white disc (the ring is the annulus between them).
    ellipse((cx - r - ring, cy - r - ring, cx + r + ring, cy + r + ring), GRAY_LINE)
    ellipse((cx - r, cy - r, cx + r, cy + r), WHITE)
    # Brand-blue inner disc.
    ellipse((cx - r + inset, cy - r + inset, cx + r - inset, cy + r - inset), BRAND)

    # White paw: one main pad plus four toes, positioned relative to the badge centre.
    px0, py0, px1, py1 = PAW_PAD
    ellipse(
        (
            cx + px0 * paw_scale,
            cy + py0 * paw_scale,
            cx + px1 * paw_scale,
            cy + py1 * paw_scale,
        ),
        WHITE,
    )
    for tx, ty, tr in PAW_TOES:
        toe_r = tr * paw_scale
        ellipse(
            (
                cx + tx * paw_scale - toe_r,
                cy + ty * paw_scale - toe_r,
                cx + tx * paw_scale + toe_r,
                cy + ty * paw_scale + toe_r,
            ),
            WHITE,
        )
    return canvas


def extract_wolf(source: Image.Image) -> Image.Image:
    """Extract the dark wolf line art from the white rounded-plate source.

    The shipped ``ic_collie.png`` paints black ink over an opaque white plate
    with a soft drop shadow in the transparent margin outside the plate. Only
    fully opaque plate pixels are considered (the shadow is dropped), and
    luminance is mapped to ink alpha so anti-aliased stroke edges survive while
    the white plate becomes transparent — the adaptive background supplies the
    white field.
    """
    rgba = source.convert("RGBA")
    width, height = rgba.size
    src = rgba.load()
    wolf = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    dst = wolf.load()

    span = INK_LUM_CLEAR - INK_LUM_SOLID
    for y in range(height):
        for x in range(width):
            red, green, blue, alpha = src[x, y]
            if alpha < 250:
                continue
            luminance = 0.299 * red + 0.587 * green + 0.114 * blue
            coverage = (INK_LUM_CLEAR - luminance) / span
            coverage = max(0.0, min(1.0, coverage))
            ink_alpha = round(coverage * 255)
            if ink_alpha:
                dst[x, y] = (INK[0], INK[1], INK[2], ink_alpha)
    return wolf


def build_adaptive_foreground(source: Image.Image, size: int) -> Image.Image:
    """Compose the transparent adaptive-icon foreground at ``size`` pixels."""
    scale = size / BASE_SIZE
    wolf = extract_wolf(source)
    wolf_bbox = wolf.getchannel("A").getbbox()
    if wolf_bbox is None:
        raise ValueError("source icon contains no extractable wolf line art")
    wolf_crop = wolf.crop(wolf_bbox)

    target_height = round(WOLF_TARGET_HEIGHT * scale)
    target_width = round(wolf_crop.width * target_height / wolf_crop.height)
    wolf_scaled = wolf_crop.resize((target_width, target_height), Image.LANCZOS)

    canvas = Image.new("RGBA", (size, size), (0, 0, 0, 0))
    center_x = WOLF_CENTER[0] * scale
    center_y = WOLF_CENTER[1] * scale
    canvas.alpha_composite(
        wolf_scaled,
        (round(center_x - target_width / 2), round(center_y - target_height / 2)),
    )

    draw_badge(
        canvas,
        cx=ADAPT_BADGE_CX * scale,
        cy=ADAPT_BADGE_CY * scale,
        r=ADAPT_BADGE_R * scale,
        ring=ADAPT_RING_WIDTH * scale,
        inset=ADAPT_BLUE_INSET * scale,
    )
    return canvas


def default_source() -> Path:
    return Path(__file__).resolve().parent.parent / "app/src/main/res/mipmap-nodpi/ic_collie.png"


def default_output() -> Path:
    return Path(__file__).resolve().parent.parent / "app/src/main/res/mipmap-nodpi/ic_collie_badge.png"


def default_foreground_output() -> Path:
    return (
        Path(__file__).resolve().parent.parent
        / "app/src/main/res/mipmap-xxxhdpi/ic_collie_badge_foreground.png"
    )


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Generate the Collie launcher badge PNG and adaptive-icon foreground.",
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
        help="Legacy badged icon PNG path (default: mipmap-nodpi/ic_collie_badge.png).",
    )
    parser.add_argument(
        "--foreground-output",
        type=Path,
        default=default_foreground_output(),
        help="Adaptive foreground PNG path (default: mipmap-xxxhdpi/ic_collie_badge_foreground.png).",
    )
    parser.add_argument(
        "--size",
        type=int,
        default=BASE_SIZE,
        help=f"Legacy output canvas size in pixels; geometry scales from the {BASE_SIZE}px design (default: {BASE_SIZE}).",
    )
    parser.add_argument(
        "--foreground-size",
        type=int,
        default=ADAPTIVE_FOREGROUND_SIZE,
        help=f"Adaptive foreground canvas size in pixels (default: {ADAPTIVE_FOREGROUND_SIZE} = 108dp at xxxhdpi).",
    )
    parser.add_argument(
        "--target",
        choices=("badge", "foreground", "both"),
        default="badge",
        help="Which asset to generate (default: badge, preserving the original behaviour).",
    )
    return parser.parse_args()


def main() -> None:
    args = parse_args()
    source = Image.open(args.source).convert("RGBA")

    if args.target in ("badge", "both"):
        legacy_source = source
        if args.size != BASE_SIZE and source.size != (args.size, args.size):
            legacy_source = source.resize((args.size, args.size), Image.LANCZOS)
        scale = args.size / BASE_SIZE
        badged = draw_badge(
            legacy_source,
            cx=BADGE_CX * scale,
            cy=BADGE_CY * scale,
            r=BADGE_R * scale,
            ring=RING_WIDTH * scale,
            inset=BLUE_INSET * scale,
        )
        args.output.parent.mkdir(parents=True, exist_ok=True)
        badged.save(args.output)
        print(f"wrote {args.output} ({badged.size[0]}x{badged.size[1]})")

    if args.target in ("foreground", "both"):
        foreground = build_adaptive_foreground(source, args.foreground_size)
        args.foreground_output.parent.mkdir(parents=True, exist_ok=True)
        foreground.save(args.foreground_output)
        print(
            f"wrote {args.foreground_output} "
            f"({foreground.size[0]}x{foreground.size[1]})"
        )


if __name__ == "__main__":
    main()
