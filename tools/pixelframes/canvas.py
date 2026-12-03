"""Drawing primitives for pixel-art frame generation.

Pure standard library: no Pillow, no numpy. Every helper clips to the canvas
bounds, so scene code never has to bounds-check.

Coordinates are pixels, origin top-left, y increasing downwards. Colours are
(r, g, b) tuples.
"""

from __future__ import annotations

import math

# A deterministic 0..1 value for an integer seed. Scenes use this instead of
# random() so a given frame is always identical, which keeps regenerated assets
# byte-for-byte stable and makes the loop seam testable.
def noise(seed) -> float:
    n = (int(seed) * 1103515245 + 12345) & 0x7FFFFFFF
    n ^= n >> 13
    n = (n * 1103515245 + 12345) & 0x7FFFFFFF
    return (n % 10000) / 10000.0


def _lattice(ix, iy, seed):
    return noise(ix * 7919 + iy * 104729 + seed * 1299709)


def vnoise(x: float, y: float, seed: int = 0, period: int = 0) -> float:
    """Smooth 0..1 value noise. With `period`, it repeats every `period` units
    in x, so a texture scrolled by exactly one period loops without a seam."""
    ix, iy = math.floor(x), math.floor(y)
    fx, fy = x - ix, y - iy
    sx, sy = fx * fx * (3 - 2 * fx), fy * fy * (3 - 2 * fy)
    x0, x1 = (ix % period, (ix + 1) % period) if period else (ix, ix + 1)
    a = _lattice(x0, iy, seed)
    b = _lattice(x1, iy, seed)
    c = _lattice(x0, iy + 1, seed)
    d = _lattice(x1, iy + 1, seed)
    return (a + (b - a) * sx) * (1 - sy) + (c + (d - c) * sx) * sy


def fbm(x: float, y: float, seed: int = 0, octaves: int = 3, period: int = 0) -> float:
    """Fractal value noise, roughly 0..1; periodic in x like `vnoise`."""
    total, amp, norm, f = 0.0, 1.0, 0.0, 1
    for o in range(octaves):
        total += vnoise(x * f, y * f, seed + o * 17, period * f if period else 0) * amp
        norm += amp
        amp *= 0.5
        f *= 2
    return total / norm


def blend(a, b, t: float):
    """Linear mix of two colours, clamped to 0..1."""
    t = max(0.0, min(1.0, t))
    return (
        int(a[0] + (b[0] - a[0]) * t),
        int(a[1] + (b[1] - a[1]) * t),
        int(a[2] + (b[2] - a[2]) * t),
    )


def loop_scroll(t: float, period: float, cycles: int, offset: float = 0.0) -> float:
    """A position that returns exactly to its start when t reaches 1.

    Scrolling scenery must complete an integer number of passes per loop or the
    animation visibly jumps when the panel restarts it. Pass the wrap distance
    as `period` and the number of passes as `cycles`.
    """
    return (offset + t * period * cycles) % period


def loop_phase(t: float, cycles: int, phase: float = 0.0) -> float:
    """Angular phase (radians) that completes `cycles` whole turns per loop."""
    return 2 * math.pi * (phase + t * cycles)


class Canvas:
    """A width x height RGB24 framebuffer."""

    def __init__(self, width: int, height: int):
        self.width = width
        self.height = height
        self.data = bytearray(width * height * 3)

    def clear(self, color=(0, 0, 0)) -> None:
        self.data[:] = bytes(color) * (self.width * self.height)

    def px(self, x, y, color) -> None:
        x = int(x)
        y = int(y)
        if 0 <= x < self.width and 0 <= y < self.height:
            i = (y * self.width + x) * 3
            self.data[i] = color[0]
            self.data[i + 1] = color[1]
            self.data[i + 2] = color[2]

    def get(self, x, y):
        """The colour at (x, y), or None outside the canvas."""
        x = int(x)
        y = int(y)
        if 0 <= x < self.width and 0 <= y < self.height:
            i = (y * self.width + x) * 3
            return (self.data[i], self.data[i + 1], self.data[i + 2])
        return None

    def mix(self, x, y, color, amount: float) -> None:
        """Blend `color` over the pixel at (x, y); amount 0 keeps it, 1 replaces it."""
        cur = self.get(x, y)
        if cur is not None:
            self.px(x, y, blend(cur, color, amount))

    def hline(self, x0, x1, y, color) -> None:
        if x1 < x0:
            x0, x1 = x1, x0
        for x in range(int(x0), int(x1) + 1):
            self.px(x, y, color)

    def vline(self, x, y0, y1, color) -> None:
        if y1 < y0:
            y0, y1 = y1, y0
        for y in range(int(y0), int(y1) + 1):
            self.px(x, y, color)

    def rect(self, x0, y0, x1, y1, color) -> None:
        for y in range(int(y0), int(y1) + 1):
            self.hline(x0, x1, y, color)

    def disc(self, cx, cy, r: float, color, dither: float = 0.0, seed: int = 0) -> None:
        """Filled disc; `dither` (0..1) randomly drops edge pixels so the shape
        fades into its background instead of ending on a hard rim."""
        for dx in range(-int(r), int(r) + 1):
            for dy in range(-int(r), int(r) + 1):
                d = dx * dx + dy * dy
                if d > r * r + 0.7:
                    continue
                if dither and d > (r * 0.55) ** 2:
                    if noise(seed + int(cx + dx) * 31 + int(cy + dy) * 17) < dither:
                        continue
                self.px(cx + dx, cy + dy, color)

    def polygon(self, points, color) -> None:
        """Fill a closed polygon (even-odd scanline). Points are (x, y) pairs;
        the fill is clipped to the canvas."""
        pts = [(float(x), float(y)) for x, y in points]
        if len(pts) < 3:
            return
        ymin = max(0, int(math.floor(min(p[1] for p in pts))))
        ymax = min(self.height - 1, int(math.ceil(max(p[1] for p in pts))))
        for y in range(ymin, ymax + 1):
            yc = y + 0.5
            xs = []
            for i in range(len(pts)):
                (x0, y0), (x1, y1) = pts[i], pts[(i + 1) % len(pts)]
                if (y0 <= yc < y1) or (y1 <= yc < y0):
                    xs.append(x0 + (yc - y0) / (y1 - y0) * (x1 - x0))
            xs.sort()
            for i in range(0, len(xs) - 1, 2):
                self.hline(int(math.floor(xs[i])), int(math.floor(xs[i + 1])), y, color)

    def line(self, x0, y0, x1, y1, color) -> None:
        """Bresenham line, clipped to the canvas."""
        x0, y0, x1, y1 = int(x0), int(y0), int(x1), int(y1)
        dx, dy = abs(x1 - x0), -abs(y1 - y0)
        sx = 1 if x0 < x1 else -1
        sy = 1 if y0 < y1 else -1
        err = dx + dy
        while True:
            self.px(x0, y0, color)
            if x0 == x1 and y0 == y1:
                return
            e2 = 2 * err
            if e2 >= dy:
                err += dy
                x0 += sx
            if e2 <= dx:
                err += dx
                y0 += sy

    def rgb24(self) -> bytes:
        return bytes(self.data)
