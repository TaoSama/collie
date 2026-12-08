#!/usr/bin/env python3
"""Generate 1024x1024 opaque sRGB PNG App Icons for Duomu iOS.

Uses only the Python standard library (zero external dependencies) with 4x
scanline supersampling. Aligns geometry and palette with the Android adaptive
launcher icon's 72dp visible viewport (108dp canvas cropped by 18dp on each
side): dark plate (#111317), white five-piece geometric paw with coral-red
(#E35D42) upper-right toe, and a lower-right coral-red circular phone badge
separated by a dark isolation gap.

Outputs pure 8-bit RGB PNGs (IHDR color_type=2, no Alpha channel) for Light,
Dark, and Tinted variants as required by Apple App Store / TestFlight checks.
"""

from __future__ import annotations

import math
import struct
import zlib
from pathlib import Path

SIZE = 1024
SUPERSAMPLE = 4
HI = SIZE * SUPERSAMPLE
BEZIER_STEPS = 48

# Visible 72dp viewport mapped from Android's 108dp adaptive icon (center [18, 90]).
VIEWPORT_DP = 72.0
ADAPTIVE_INSET_DP = 18.0

# Canonical 64x64 paw optical center and scale inside the 108dp adaptive grid.
PAW_OPTICAL_CX = 32.0
PAW_OPTICAL_CY = 31.46
PAW_SCALE = 1.10
PAW_OX = (51.0 - ADAPTIVE_INSET_DP) - PAW_OPTICAL_CX * PAW_SCALE
PAW_OY = (50.5 - ADAPTIVE_INSET_DP) - PAW_OPTICAL_CY * PAW_SCALE

# Four tilted oval toes in 64x64 canonical space: (cx, cy, rx, ry, deg, is_accent).
TOES = (
    (14.4, 27.4, 4.7, 6.2, -22.0, False),
    (25.6, 17.8, 4.9, 6.5, -8.0, False),
    (38.4, 17.8, 4.9, 6.5, 8.0, True),
    (49.6, 27.4, 4.7, 6.2, 22.0, False),
)

# Main pad cubic Bezier segments in 64x64 canonical space: (p0, p1, p2, p3).
PAD_SEGMENTS = (
    ((32.0, 30.8), (39.4, 30.8), (46.4, 36.8), (46.4, 43.8)),
    ((46.4, 43.8), (46.4, 48.6), (42.8, 51.6), (38.4, 51.6)),
    ((38.4, 51.6), (35.8, 51.6), (34.0, 50.2), (32.0, 50.2)),
    ((32.0, 50.2), (30.0, 50.2), (28.2, 51.6), (25.6, 51.6)),
    ((25.6, 51.6), (21.2, 51.6), (17.6, 48.6), (17.6, 43.8)),
    ((17.6, 43.8), (17.6, 36.8), (24.6, 30.8), (32.0, 30.8)),
)

# Lower-right circular phone badge in 72dp viewport space (108dp coordinates minus 18dp).
# Stays well inside iOS superellipse mask (disc clearance > 160px at 1024px).
BADGE_CX = 70.00 - ADAPTIVE_INSET_DP
BADGE_CY = 70.00 - ADAPTIVE_INSET_DP
BADGE_GAP_R = 9.30
BADGE_DISC_R = 7.50
PHONE_BODY = (66.92 - ADAPTIVE_INSET_DP, 65.28 - ADAPTIVE_INSET_DP, 6.15, 9.45, 1.50)
PHONE_SCREEN = (68.28 - ADAPTIVE_INSET_DP, 66.69 - ADAPTIVE_INSET_DP, 3.44, 5.10, 0.60)


def sample_cubic(
    p0: tuple[float, float],
    p1: tuple[float, float],
    p2: tuple[float, float],
    p3: tuple[float, float],
    steps: int = BEZIER_STEPS,
) -> list[tuple[float, float]]:
    pts: list[tuple[float, float]] = []
    for i in range(steps):
        t = i / steps
        mt = 1.0 - t
        x = mt**3 * p0[0] + 3 * mt**2 * t * p1[0] + 3 * mt * t**2 * p2[0] + t**3 * p3[0]
        y = mt**3 * p0[1] + 3 * mt**2 * t * p1[1] + 3 * mt * t**2 * p2[1] + t**3 * p3[1]
        pts.append((x, y))
    return pts


def oval_polygon(
    cx: float, cy: float, rx: float, ry: float, deg: float
) -> list[tuple[float, float]]:
    k = 0.55228475
    segs = (
        ((0.0, -ry), (rx * k, -ry), (rx, -ry * k), (rx, 0.0)),
        ((rx, 0.0), (rx, ry * k), (rx * k, ry), (0.0, ry)),
        ((0.0, ry), (-rx * k, ry), (-rx, ry * k), (-rx, 0.0)),
        ((-rx, 0.0), (-rx, -ry * k), (-rx * k, -ry), (0.0, -ry)),
    )
    rad = math.radians(deg)
    ca, sa = math.cos(rad), math.sin(rad)

    def xform(pt: tuple[float, float]) -> tuple[float, float]:
        return (cx + pt[0] * ca - pt[1] * sa, cy + pt[0] * sa + pt[1] * ca)

    pts: list[tuple[float, float]] = []
    for p0, p1, p2, p3 in segs:
        pts.extend(sample_cubic(xform(p0), xform(p1), xform(p2), xform(p3)))
    return pts


def rasterize_polygon_mask(poly: list[tuple[float, float]], width: int, height: int) -> list[list[tuple[int, int]]]:
    """Return horizontal inclusive-exclusive [x0, x1) spans per scanline."""
    n = len(poly)
    edges = []
    min_y = height
    max_y = 0
    for i in range(n):
        x0, y0 = poly[i]
        x1, y1 = poly[(i + 1) % n]
        if abs(y1 - y0) < 1e-9:
            continue
        if y0 > y1:
            x0, y0, x1, y1 = x1, y1, x0, y0
        edges.append((y0, y1, x0, (x1 - x0) / (y1 - y0)))
        if y0 < min_y:
            min_y = y0
        if y1 > max_y:
            max_y = y1

    spans: list[list[tuple[int, int]]] = [[] for _ in range(height)]
    y_start = max(0, int(min_y))
    y_end = min(height - 1, int(max_y) + 1)
    for y in range(y_start, y_end + 1):
        yc = y + 0.5
        xs = []
        for y0, y1, x0, inv_slope in edges:
            if y0 <= yc < y1:
                xs.append(x0 + (yc - y0) * inv_slope)
        if len(xs) < 2:
            continue
        xs.sort()
        row = spans[y]
        for i in range(0, len(xs) - 1, 2):
            xa = max(0, int(xs[i] + 0.5))
            xb = min(width, int(xs[i + 1] + 0.5))
            if xb > xa:
                row.append((xa, xb))
    return spans


def fill_polygon(hi_buf: bytearray, poly: list[tuple[float, float]], fill_id: int) -> None:
    spans = rasterize_polygon_mask(poly, HI, HI)
    for y, row_spans in enumerate(spans):
        if not row_spans:
            continue
        row_off = y * HI
        for xa, xb in row_spans:
            hi_buf[row_off + xa : row_off + xb] = bytes([fill_id]) * (xb - xa)


def fill_circle(hi_buf: bytearray, cx: float, cy: float, radius: float, fill_id: int) -> None:
    y_start = max(0, int(cy - radius))
    y_end = min(HI - 1, int(cy + radius) + 1)
    r2 = radius * radius
    for y in range(y_start, y_end + 1):
        dy = (y + 0.5) - cy
        rem = r2 - dy * dy
        if rem <= 0.0:
            continue
        dx = math.sqrt(rem)
        xa = max(0, int(cx - dx + 0.5))
        xb = min(HI, int(cx + dx + 0.5))
        if xb > xa:
            row_off = y * HI
            hi_buf[row_off + xa : row_off + xb] = bytes([fill_id]) * (xb - xa)


def fill_rounded_rect(
    hi_buf: bytearray,
    x: float,
    y: float,
    w: float,
    h: float,
    radius: float,
    fill_id: int,
) -> None:
    r = min(radius, w * 0.5, h * 0.5)
    r2 = r * r
    y_start = max(0, int(y))
    y_end = min(HI - 1, int(y + h) + 1)
    top_inner = y + r
    bot_inner = y + h - r
    for row in range(y_start, y_end + 1):
        yc = row + 0.5
        if yc < y or yc > y + h:
            continue
        if yc < top_inner:
            dy = top_inner - yc
            inset = r - math.sqrt(max(0.0, r2 - dy * dy))
        elif yc > bot_inner:
            dy = yc - bot_inner
            inset = r - math.sqrt(max(0.0, r2 - dy * dy))
        else:
            inset = 0.0
        xa = max(0, int(x + inset + 0.5))
        xb = min(HI, int(x + w - inset + 0.5))
        if xb > xa:
            row_off = row * HI
            hi_buf[row_off + xa : row_off + xb] = bytes([fill_id]) * (xb - xa)


def render_icon(
    bg: tuple[int, int, int],
    main_fg: tuple[int, int, int],
    accent_fg: tuple[int, int, int],
) -> bytes:
    """Render a 1024x1024 opaque 8-bit RGB PNG (color_type=2, no alpha)."""
    # 0 = bg, 1 = main_fg, 2 = accent_fg
    hi_buf = bytearray(HI * HI)
    unit = HI / VIEWPORT_DP

    def map_pt(pt: tuple[float, float]) -> tuple[float, float]:
        return ((PAW_OX + pt[0] * PAW_SCALE) * unit, (PAW_OY + pt[1] * PAW_SCALE) * unit)

    # 1. Five-piece geometric paw (four tilted toes + main pad)
    for cx, cy, rx, ry, deg, is_accent in TOES:
        poly = oval_polygon(
            (PAW_OX + cx * PAW_SCALE) * unit,
            (PAW_OY + cy * PAW_SCALE) * unit,
            rx * PAW_SCALE * unit,
            ry * PAW_SCALE * unit,
            deg,
        )
        fill_polygon(hi_buf, poly, 2 if is_accent else 1)

    pad_pts: list[tuple[float, float]] = []
    for p0, p1, p2, p3 in PAD_SEGMENTS:
        pad_pts.extend(sample_cubic(map_pt(p0), map_pt(p1), map_pt(p2), map_pt(p3)))
    fill_polygon(hi_buf, pad_pts, 1)

    # 2. Lower-right circular phone badge (dark isolation gap -> accent disc -> phone body -> screen)
    fill_circle(hi_buf, BADGE_CX * unit, BADGE_CY * unit, BADGE_GAP_R * unit, 0)
    fill_circle(hi_buf, BADGE_CX * unit, BADGE_CY * unit, BADGE_DISC_R * unit, 2)
    bx, by, bw, bh, br = PHONE_BODY
    fill_rounded_rect(hi_buf, bx * unit, by * unit, bw * unit, bh * unit, br * unit, 1)
    sx, sy, sw, sh, sr = PHONE_SCREEN
    fill_rounded_rect(hi_buf, sx * unit, sy * unit, sw * unit, sh * unit, sr * unit, 2)

    # Box-filter downsample HI x HI -> SIZE x SIZE into PNG scanlines (filter byte 0 + RGB).
    bg_r, bg_g, bg_b = bg
    mf_r, mf_g, mf_b = main_fg
    af_r, af_g, af_b = accent_fg
    ss = SUPERSAMPLE
    ss2 = ss * ss
    raw_rows = bytearray(SIZE * (1 + SIZE * 3))
    stride = 1 + SIZE * 3
    palette_r = (bg_r, mf_r, af_r)
    palette_g = (bg_g, mf_g, af_g)
    palette_b = (bg_b, mf_b, af_b)

    for y in range(SIZE):
        out_row = y * stride
        raw_rows[out_row] = 0  # PNG filter type None
        y0 = y * ss
        r0 = hi_buf[(y0) * HI : (y0 + 1) * HI]
        r1 = hi_buf[(y0 + 1) * HI : (y0 + 2) * HI]
        r2 = hi_buf[(y0 + 2) * HI : (y0 + 3) * HI]
        r3 = hi_buf[(y0 + 3) * HI : (y0 + 4) * HI]
        p = out_row + 1
        for x in range(SIZE):
            x0 = x * ss
            x4 = x0 + 4
            # Fast path when all 16 subpixels share the same color id
            first = r0[x0]
            if (
                r0[x0] == first and r0[x0 + 1] == first and r0[x0 + 2] == first and r0[x0 + 3] == first
                and r1[x0] == first and r1[x0 + 1] == first and r1[x0 + 2] == first and r1[x0 + 3] == first
                and r2[x0] == first and r2[x0 + 1] == first and r2[x0 + 2] == first and r2[x0 + 3] == first
                and r3[x0] == first and r3[x0 + 1] == first and r3[x0 + 2] == first and r3[x0 + 3] == first
            ):
                raw_rows[p] = palette_r[first]
                raw_rows[p + 1] = palette_g[first]
                raw_rows[p + 2] = palette_b[first]
            else:
                sr_acc = sg_acc = sb_acc = 0
                for row in (r0, r1, r2, r3):
                    for idx in range(x0, x4):
                        cid = row[idx]
                        sr_acc += palette_r[cid]
                        sg_acc += palette_g[cid]
                        sb_acc += palette_b[cid]
                raw_rows[p] = (sr_acc + ss2 // 2) // ss2
                raw_rows[p + 1] = (sg_acc + ss2 // 2) // ss2
                raw_rows[p + 2] = (sb_acc + ss2 // 2) // ss2
            p += 3

    return encode_png_rgb(SIZE, SIZE, bytes(raw_rows))


def png_chunk(ctype: bytes, data: bytes) -> bytes:
    crc = zlib.crc32(ctype + data) & 0xFFFFFFFF
    return struct.pack(">I", len(data)) + ctype + data + struct.pack(">I", crc)


def encode_png_rgb(width: int, height: int, raw_scanlines: bytes) -> bytes:
    sig = b"\x89PNG\r\n\x1a\n"
    # bit_depth=8, color_type=2 (Truecolor RGB, NO alpha channel)
    ihdr = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    # sRGB perceptual rendering intent chunk
    srgb = b"\x00"
    idat = zlib.compress(raw_scanlines, level=9)
    return (
        sig
        + png_chunk(b"IHDR", ihdr)
        + png_chunk(b"sRGB", srgb)
        + png_chunk(b"IDAT", idat)
        + png_chunk(b"IEND", b"")
    )


def main() -> None:
    out_dir = Path(__file__).resolve().parent.parent / "Duomu/Resources/Assets.xcassets/AppIcon.appiconset"
    out_dir.mkdir(parents=True, exist_ok=True)

    variants = [
        # Universal / Light icon: #111317 plate + white paw + coral #E35D42 accent toe & phone badge
        ("AppIcon.png", (17, 19, 23), (255, 255, 255), (227, 93, 66)),
        # iOS 18 Dark icon: deep #0B0B0C surface + white paw + coral #E35D42 accent toe & phone badge
        ("AppIcon-Dark.png", (11, 11, 12), (255, 255, 255), (227, 93, 66)),
        # iOS 18 Tinted icon: dark plate + crisp luminance hierarchy for paw and phone badge under tinting
        ("AppIcon-Tinted.png", (17, 19, 23), (245, 245, 245), (148, 148, 148)),
    ]

    for filename, bg, main_fg, accent_fg in variants:
        png_bytes = render_icon(bg=bg, main_fg=main_fg, accent_fg=accent_fg)
        target = out_dir / filename
        target.write_bytes(png_bytes)
        w, h, bd, ct = struct.unpack(">IIBB", png_bytes[16:26])
        assert w == 1024 and h == 1024 and bd == 8 and ct == 2, f"Invalid PNG header for {filename}"
        print(f"generated {target.name}: {w}x{h} RGB (color_type={ct}, {len(png_bytes)} bytes)")


if __name__ == "__main__":
    main()
