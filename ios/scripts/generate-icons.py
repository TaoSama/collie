#!/usr/bin/env python3
"""Generate 1024x1024 opaque sRGB PNG App Icons for Duomu iOS (B1 Paw Mark).

Uses only the Python standard library (zero external dependencies) with exact
cubic Bezier geometry from `web/icon.svg` and 4x scanline supersampling.
Outputs pure 8-bit RGB PNGs (IHDR color_type=2, no Alpha channel) as required
by Apple App Store / TestFlight validation.
"""

from __future__ import annotations

import struct
import zlib
from pathlib import Path

SIZE = 1024
SUPERSAMPLE = 4
HI = SIZE * SUPERSAMPLE
BEZIER_STEPS = 48

# Exact 5 cubic Bezier paths from web/icon.svg (64x64 canonical space).
# Format: list of (segments, is_accent) where each segment is (p0, p1, p2, p3).
PAW_SHAPES = [
    # Toe 1 (far left)
    (
        [
            ((11.28, 21.24), (13.78, 20.23), (16.89, 22.08), (18.23, 25.38)),
            ((18.23, 25.38), (19.56, 28.69), (18.61, 32.18), (16.11, 33.19)),
            ((16.11, 33.19), (13.61, 34.21), (10.50, 32.35), (9.16, 29.05)),
            ((9.16, 29.05), (7.83, 25.75), (8.78, 22.25), (11.28, 21.24)),
        ],
        False,
    ),
    # Toe 2 (upper left)
    (
        [
            ((24.40, 10.54), (27.19, 10.15), (29.87, 12.83), (30.39, 16.52)),
            ((30.39, 16.52), (30.91, 20.22), (29.07, 23.53), (26.28, 23.93)),
            ((26.28, 23.93), (23.50, 24.32), (20.82, 21.64), (20.30, 17.94)),
            ((20.30, 17.94), (19.78, 14.24), (21.62, 10.93), (24.40, 10.54)),
        ],
        False,
    ),
    # Toe 3 (upper right - coral accent #E35D42)
    (
        [
            ((39.60, 10.54), (42.38, 10.93), (44.22, 14.24), (43.70, 17.94)),
            ((43.70, 17.94), (43.18, 21.64), (40.50, 24.32), (37.72, 23.93)),
            ((37.72, 23.93), (34.93, 23.53), (33.09, 20.22), (33.61, 16.52)),
            ((33.61, 16.52), (34.13, 12.83), (36.81, 10.15), (39.60, 10.54)),
        ],
        True,
    ),
    # Toe 4 (far right)
    (
        [
            ((52.72, 21.24), (55.22, 22.25), (56.17, 25.75), (54.84, 29.05)),
            ((54.84, 29.05), (53.50, 32.35), (50.39, 34.21), (47.89, 33.19)),
            ((47.89, 33.19), (45.39, 32.18), (44.44, 28.69), (45.77, 25.38)),
            ((45.77, 25.38), (47.11, 22.08), (50.22, 20.23), (52.72, 21.24)),
        ],
        False,
    ),
    # Main pad
    (
        [
            ((32.00, 30.75), (39.70, 30.75), (46.98, 36.99), (46.98, 44.27)),
            ((46.98, 44.27), (46.98, 49.26), (43.23, 52.38), (38.66, 52.38)),
            ((38.66, 52.38), (35.95, 52.38), (34.08, 50.93), (32.00, 50.93)),
            ((32.00, 50.93), (29.92, 50.93), (28.05, 52.38), (25.34, 52.38)),
            ((25.34, 52.38), (20.77, 52.38), (17.02, 49.26), (17.02, 44.27)),
            ((17.02, 44.27), (17.02, 36.99), (24.30, 30.75), (32.00, 30.75)),
        ],
        False,
    ),
]


def sample_polygon(segments: list, scale: float, offset: float, unit: float) -> list[tuple[float, float]]:
    pts: list[tuple[float, float]] = []
    for p0, p1, p2, p3 in segments:
        for i in range(BEZIER_STEPS):
            t = i / BEZIER_STEPS
            mt = 1.0 - t
            x = mt**3 * p0[0] + 3 * mt**2 * t * p1[0] + 3 * mt * t**2 * p2[0] + t**3 * p3[0]
            y = mt**3 * p0[1] + 3 * mt**2 * t * p1[1] + 3 * mt * t**2 * p2[1] + t**3 * p3[1]
            pts.append(((offset + x * scale) * unit, (offset + y * scale) * unit))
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


def render_icon(
    bg: tuple[int, int, int],
    main_fg: tuple[int, int, int],
    accent_fg: tuple[int, int, int],
) -> bytes:
    """Render a 1024x1024 opaque 8-bit RGB PNG (color_type=2, no alpha)."""
    # 0 = bg, 1 = main_fg, 2 = accent_fg
    hi_buf = bytearray(HI * HI)
    unit = HI / 64.0
    scale = 0.78
    offset = 64.0 * (1.0 - scale) / 2.0

    for segments, is_accent in PAW_SHAPES:
        poly = sample_polygon(segments, scale=scale, offset=offset, unit=unit)
        spans = rasterize_polygon_mask(poly, HI, HI)
        fill_id = 2 if is_accent else 1
        for y, row_spans in enumerate(spans):
            if not row_spans:
                continue
            row_off = y * HI
            for xa, xb in row_spans:
                hi_buf[row_off + xa : row_off + xb] = bytes([fill_id]) * (xb - xa)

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
                sr = sg = sb = 0
                for row in (r0, r1, r2, r3):
                    for idx in range(x0, x4):
                        cid = row[idx]
                        sr += palette_r[cid]
                        sg += palette_g[cid]
                        sb += palette_b[cid]
                raw_rows[p] = (sr + ss2 // 2) // ss2
                raw_rows[p + 1] = (sg + ss2 // 2) // ss2
                raw_rows[p + 2] = (sb + ss2 // 2) // ss2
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
        # Universal / Light icon: aligned with Web PWA & Android dark plate (#111317) + white paw + coral #E35D42 toe
        ("AppIcon.png", (17, 19, 23), (255, 255, 255), (227, 93, 66)),
        # iOS 18 Dark icon: deep #0B0B0C surface + white paw + coral #E35D42 toe
        ("AppIcon-Dark.png", (11, 11, 12), (255, 255, 255), (227, 93, 66)),
        # iOS 18 Tinted icon: dark plate + crisp monochrome paw for system tinting
        ("AppIcon-Tinted.png", (17, 19, 23), (242, 242, 240), (205, 205, 205)),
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
