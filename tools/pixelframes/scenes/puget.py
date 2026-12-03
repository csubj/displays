"""Puget Sound backdrop shared by the scenes in this directory.

Night storm sky, the Seattle skyline with the Space Needle, and the water the
vessel works in. Scenes call these in order and then draw their subject on top:

    draw_sky(c, t); draw_city(c); draw_lightning(c, frame); draw_water(c, t, frame)
    <subject>
    draw_water_near(c, t, frame)   # foreground swell, drawn over the subject

The horizon and waterline rows are module constants so a scene can line its
subject up with the water without recomputing them.
"""

from __future__ import annotations

import math

from canvas import blend, loop_phase, loop_scroll, noise

# ---------------------------------------------------------------- palette ----
SKY_TOP = (13, 18, 32)
SKY_MID = (30, 40, 60)
SKY_LOW = (58, 72, 94)
CLOUD_CORE = (22, 28, 44)
CLOUD_MID = (44, 54, 74)
CLOUD_HI = (88, 102, 124)

CITY = (10, 15, 26)
CITY_LIT = (128, 116, 82)

WATER_FAR = (18, 62, 78)
WATER_MID = (10, 42, 58)
WATER_NEAR = (5, 22, 36)
CREST = (150, 196, 212)
FOAM = (232, 246, 250)
SPRAY = (250, 254, 255)

HORIZON = 30

def draw_sky(c, t):
    for y in range(0, HORIZON + 1):
        if y < 9:
            col = blend(SKY_TOP, SKY_MID, y / 9)
        else:
            col = blend(SKY_MID, SKY_LOW, (y - 9) / max(1, HORIZON - 9))
        c.hline(0, c.width - 1, y, col)

    # storm cells drifting with the wind: solid cores, dithered edges
    for k in range(5):
        rx = 9 + noise(k * 11) * 8
        ry = 3 + noise(k * 11 + 1) * 3
        cx = loop_scroll(t, 78, 2, noise(k * 11 + 2) * 78) - 8
        cy = 3 + noise(k * 11 + 4) * 11
        for dx in range(int(-rx) - 2, int(rx) + 3):
            for dy in range(int(-ry) - 2, int(ry) + 3):
                x, y = cx + dx, cy + dy
                d = (dx / rx) ** 2 + (dy / ry) ** 2
                if d > 1.3:
                    continue
                if d > 0.72:
                    if noise(int(x) * 53 + int(y) * 29 + k) < 0.45:
                        continue
                    col = CLOUD_MID
                elif dy > ry * 0.2:
                    col = CLOUD_CORE
                else:
                    col = CLOUD_MID
                c.px(x, y, col)
        for dx in range(int(-rx * 0.6), int(rx * 0.6)):
            if noise(int(cx + dx) * 7 + k) > 0.55:
                c.px(cx + dx, cy + ry + 1, blend(CLOUD_HI, SKY_LOW, 0.45))

    # ragged cloud bank on the horizon
    for k in range(3):
        cx = loop_scroll(t, 74, 3, noise(k * 31 + 5) * 74) - 6
        for dx in range(18):
            x = cx + dx
            if x < 0 or x >= c.width:
                continue
            hgt = 1 + int(noise(int(x) * 13 + k) * 2)
            for dy in range(hgt):
                c.px(x, HORIZON - 5 + dy, CLOUD_MID if dy else CLOUD_CORE)

def draw_lightning(c, frame):
    # one brief flash early in the loop so the sky feels alive
    if frame in (12, 13, 14):
        boost = {12: 16, 13: 38, 14: 14}[frame]
        for y in range(0, HORIZON):
            for x in range(c.width):
                i = (y * c.width + x) * 3
                c.data[i] = min(255, c.data[i] + boost)
                c.data[i + 1] = min(255, c.data[i + 1] + boost)
                c.data[i + 2] = min(255, c.data[i + 2] + int(boost * 1.15))

def draw_city(c):
    # Space Needle: thin column, wide saucer, spire, splayed legs
    c.vline(5, 17, HORIZON, CITY)
    c.rect(2, 16, 8, 17, CITY)
    c.hline(1, 9, 15, CITY)
    c.vline(5, 12, 14, CITY)
    c.px(5, 11, CITY)
    for x in (2, 3, 7, 8):
        c.px(x, HORIZON - 1, CITY)
        c.px(x, HORIZON - 2, CITY)
    c.hline(3, 7, HORIZON - 3, CITY)

    blocks = [(11, 24, 13), (14, 27, 17), (18, 22, 21), (22, 26, 25),
              (26, 23, 29), (30, 27, 33), (34, 22, 37), (41, 26, 44),
              (45, 23, 48), (50, 27, 53), (54, 24, 57), (58, 26, 63)]
    for x0, ytop, x1 in blocks:
        c.rect(x0, ytop, x1, HORIZON, CITY)
        for k in range(2):
            wx = x0 + 1 + int(noise(x0 * 13 + k) * max(1, x1 - x0 - 1))
            wy = ytop + 2 + int(noise(x0 * 17 + k) * max(1, HORIZON - ytop - 3))
            c.px(wx, wy, CITY_LIT)

def swell(c, base, amp, period_px, cycles, t, band, frame):
    """One rolling swell: dark face, foam only on the crest."""
    for x in range(c.width):
        ph = loop_phase(t, cycles, x / period_px)
        y = base + int(round(math.sin(ph) * amp))
        for yy in range(y, c.height):
            c.px(x, yy, WATER_NEAR if yy > y + 1 else blend(WATER_NEAR, CREST, 0.22))
        s = math.sin(ph)
        if s > 0.5:
            c.px(x, y - 1, blend(CREST, WATER_NEAR, 0.25))
            c.px(x, y - 2, CREST)
            if s > 0.9 and noise(x * 7 + band * 19 + frame // 2) > 0.45:
                c.px(x, y - 3, FOAM)
        elif s < -0.3:
            c.px(x, y, blend(WATER_NEAR, WATER_MID, 0.6))

def draw_water(c, t, frame):
    for y in range(HORIZON, c.height):
        if y < HORIZON + 4:
            col = WATER_FAR
        elif y < 40:
            col = blend(WATER_FAR, WATER_MID, (y - HORIZON) / 10)
        else:
            col = blend(WATER_MID, WATER_NEAR, min(1.0, (y - 40) / 12))
        c.hline(0, c.width - 1, y, col)

    # horizon chop
    for k in range(12):
        x = loop_scroll(t, 80, 3, noise(k) * 80) - 8
        y = HORIZON + 1 + int(noise(k + 2) * 2)
        c.hline(x, x + 1 + int(noise(k + 3) * 3), y, blend(WATER_FAR, CREST, 0.45))

    # chop streaking past the hull: the speed cue
    for k in range(10):
        x = loop_scroll(t, 84, 5, noise(k * 5 + 1) * 84) - 10
        y = 33 + int(noise(k * 5 + 2) * 10)
        ln = 3 + int(noise(k * 5 + 3) * 7)
        col = blend(CREST, WATER_MID, 0.35 + noise(k * 5 + 4) * 0.45)
        c.hline(x, x + ln, y, col)

    swell(c, 46, 1.0, 34, 2, t, 0, frame)

def draw_water_near(c, t, frame):
    swell(c, 56, 2.2, 34, 3, t, 1, frame)
    swell(c, 61, 2.8, 28, 4, t, 2, frame)
    # foam streaks dragged through the water, angled with the direction of travel
    for k in range(4):
        x = loop_scroll(t, 88, 6, noise(k * 7 + 1) * 88) - 12
        y = 52 + int(noise(k * 7 + 2) * 11)
        ln = 3 + int(noise(k * 7 + 3) * 7)
        col = blend(FOAM, CREST, noise(k * 7 + 4) * 0.8)
        for dx in range(ln):
            c.px(x + dx, y - int(dx * 0.25), col)
        c.px(x + ln, y - int(ln * 0.25), blend(col, WATER_NEAR, 0.5))

