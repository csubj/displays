"""Bus board backgrounds: a Metro (green) or RapidRide (red) coach at the curb.

The Pixoo bus board is a 64x64 frame split in two:

    rows 0..17   STRIP: an animated street scene. The bus stays put while the
                 road dashes and street lamps scroll past it, its wheels turn,
                 and the weather (rain, snow, fog, clouds, sun or moon) plays
                 over the sky.
    rows 18..63  BOARD: a flat dark panel that is identical in every frame.
                 displayd draws the stop label and the arrival rows on it, so
                 the countdowns never shimmer while the strip animates.

Scenes register as `bus-board-<condition>-<day|night>` for the five board
conditions. `bus_set.py` renders the set into assets/animations/bus-board/
with a manifest displayd loads like the ferry set's.

Every moving element completes a whole number of passes per loop (see
canvas.loop_scroll), so the panel can restart the animation with no jump.
"""

from __future__ import annotations

from animation import Scene
from canvas import blend, fbm, loop_phase, loop_scroll, noise
from scenes import register
from scenes.weather import BY_NAME, look, scale

import math

STRIP_H = 18           # rows 0..17 animate
BOARD_TOP = STRIP_H    # rows 18..63 are the static board
BOARD = (9, 11, 17)
BOARD_EDGE = (22, 30, 40)

FRAMES = 20
DELAY_MS = 150

ROAD_TOP = 14          # sidewalk row; asphalt below it
HORIZON = 11           # skyline base

# Liveries: King County Metro coaches are green, RapidRide coaches red. Each
# has a pale upper body, a coloured skirt and a contrasting belt line.
LIVERIES = {
    "metro": {"body": (232, 234, 230), "shade": (184, 188, 186),
              "skirt": (20, 112, 64), "belt": (150, 200, 60)},
    "rapidride": {"body": (226, 226, 228), "shade": (176, 176, 182),
                  "skirt": (196, 30, 36), "belt": (250, 196, 30)},
}
GLASS = (40, 52, 64)
GLASS_HI = (110, 132, 150)
TYRE = (22, 22, 24)
HUB = (150, 150, 154)
SIGN = (255, 168, 0)
WARM = (255, 214, 140)
HEADLIGHT = (255, 246, 214)
TAIL = (220, 30, 24)

# Board conditions: the five backdrops and which ferry-set weather condition
# supplies each one's sky palette and lighting.
BOARD_CONDITIONS = {
    "clear": "clear",
    "cloudy": "cloudy",
    "rain": "rain",
    "snow": "snow",
    "fog": "fog",
}

# WMO weather codes per board condition. Every code the ferry set knows maps to
# exactly one board condition (partly cloudy reads as clear, drizzle and
# thunderstorms as rain).
BOARD_WMO = {
    "clear": (0, 1, 2),
    "cloudy": (3,),
    "fog": (45, 48),
    "rain": (51, 53, 55, 56, 57, 61, 63, 65, 66, 67, 80, 81, 82, 95, 96, 99),
    "snow": (71, 73, 75, 77, 85, 86),
}


def set_name(livery: str) -> str:
    return "bus-board" if livery == "metro" else f"bus-board-{livery}"


def variant_name(condition: str, night: bool, livery: str = "metro") -> str:
    return f"{set_name(livery)}-{condition}-{'night' if night else 'day'}"


# ------------------------------------------------------------------ strip ----
def _sky(c, lk, t, cond):
    stops = lk.sky
    for y in range(ROAD_TOP):
        s = y / (ROAD_TOP - 1) * (len(stops) - 1)
        i = min(int(s), len(stops) - 2)
        col = blend(stops[i], stops[i + 1], s - i)
        c.hline(0, 63, y, col)
    if cond == "clear":
        if lk.night:
            for k in range(14):
                x, y = int(noise(k * 13 + 1) * 64), int(noise(k * 29 + 7) * 8)
                tw = 0.55 + 0.45 * math.sin(loop_phase(t, 1 + k % 3, noise(k)))
                c.px(x, y, blend(lk.sky[0], (230, 232, 255), tw))
            c.disc(55, 3, 2, (226, 228, 214))
            c.px(56, 2, lk.sky[0])
            c.px(57, 3, lk.sky[0])
        else:
            c.disc(55, 3, 2.3, (255, 240, 180))
            c.disc(55, 3, 1.2, (255, 252, 230))
    elif cond in ("cloudy", "rain", "snow"):
        hi, lo = lk.cloud_hi, lk.cloud_lo
        if cond == "rain":
            hi, lo = blend(hi, (0, 0, 0), 0.15), blend(lo, (0, 0, 0), 0.2)
        # Clouds hold still (a whole screen per 3 s loop would race); their
        # edges breathe once per loop instead.
        edge = 0.48 + 0.03 * math.sin(loop_phase(t, 1))
        for y in range(0, 8):
            for x in range(64):
                v = fbm(x / 16.0, y / 4.0, seed=5, period=4)
                if v > edge:
                    k = min(1.0, (v - edge) * 4)
                    c.mix(x, y, blend(lo, hi, 1 - y / 8), 0.5 + 0.5 * k)


def _skyline(c, lk):
    base = scale((26, 32, 44), 0.6 if lk.night else 1.0)
    if not lk.night:
        base = blend(lk.horizon, (40, 48, 62), 0.55)
    # Space Needle at x=9: shaft, saucer and spire.
    c.vline(9, 4, HORIZON, base)
    c.hline(7, 11, 5, base)
    c.hline(6, 12, 6, base)
    c.px(9, 3, base)
    c.px(9, 2, base)
    towers = [(15, 7, 3), (19, 5, 3), (23, 8, 2), (26, 6, 4), (31, 9, 3), (35, 4, 3),
              (39, 7, 2), (42, 8, 4), (47, 6, 3), (51, 9, 3), (55, 7, 4), (60, 8, 4)]
    for x, top, w in towers:
        c.rect(x, top, x + w - 1, HORIZON, base)
        if lk.night:
            for yy in range(top + 1, HORIZON, 2):
                for xx in range(x, x + w):
                    if noise(xx * 31 + yy * 7) > 0.55:
                        c.px(xx, yy, blend(base, WARM, 0.55))
    c.hline(0, 63, HORIZON, blend(base, (0, 0, 0), 0.2))
    # Low hedge line between skyline and street.
    for x in range(64):
        c.px(x, HORIZON + 1, blend(base, (20, 40, 26), 0.6))
        c.px(x, HORIZON + 2, blend(base, (16, 34, 22), 0.75))


def _street(c, lk, t):
    light = lk.light
    walk = scale((150, 150, 146), light)
    curb = scale((112, 112, 110), light)
    asphalt = scale((52, 54, 58), light)
    dash = scale((214, 206, 160), light)
    c.hline(0, 63, ROAD_TOP, walk)
    c.hline(0, 63, ROAD_TOP + 1, curb)
    for y in range(ROAD_TOP + 2, STRIP_H):
        c.hline(0, 63, y, asphalt)
    # The street moves 32 px per loop under the bus: lane dashes 4 on, 4 off
    # (four periods per loop) and street lamps every 32 px (one period), so
    # both pass at the same speed.
    off = int(loop_scroll(t, 8, 4))
    for x in range(64):
        if (x + off) % 8 < 4:
            c.px(x, STRIP_H - 1, dash)
    lx = int(round(loop_scroll(t, 32, 1)))
    for k in range(3):
        x = k * 32 - lx
        pole = scale((70, 74, 80), light)
        c.vline(x, 5, ROAD_TOP - 1, pole)
        c.hline(x, x + 2, 5, pole)
        head = WARM if lk.night else scale((210, 214, 220), light)
        c.px(x + 2, 6, head)
        if lk.night:
            for dy in range(1, 4):
                c.mix(x + 2, 6 + dy, WARM, 0.28 / dy)


def _bus(c, lk, t, frame, livery):
    # The coach is the subject: street lamps keep it readable at night even
    # when the scene light is a quarter of daylight.
    light = tuple(max(k, 0.58) for k in lk.light)
    x0, x1 = 18, 45          # 28 px coach, front at the right
    top, bottom = 6, 14      # roof row .. lower body row
    lv = LIVERIES[livery]
    body = scale(lv["body"], light)
    shade = scale(lv["shade"], light)
    c.rect(x0 + 1, top, x1 - 1, bottom, body)
    c.hline(x0 + 2, x1 - 2, top - 1, shade)          # roof line
    c.vline(x0, top + 1, bottom, shade)              # rear
    c.vline(x1, top + 1, bottom, body)               # nose
    # Coloured skirt with a belt line above it.
    c.rect(x0, top + 5, x1, bottom, scale(lv["skirt"], light))
    c.hline(x0, x1, top + 5, scale(lv["belt"], light))
    # Windows: passenger glass, then the windscreen.
    glass = WARM if lk.night else scale(GLASS, light)
    hi = blend(WARM, (255, 255, 255), 0.3) if lk.night else scale(GLASS_HI, light)
    for wx in range(x0 + 2, x1 - 5, 4):
        c.rect(wx, top + 1, wx + 2, top + 3, glass)
        c.px(wx, top + 1, hi)
    c.rect(x1 - 3, top + 1, x1 - 1, top + 4, scale(GLASS, light) if not lk.night else blend(GLASS, WARM, 0.25))
    c.px(x1 - 1, top + 1, hi)
    # Door (front, right side faces the curb in elevation).
    c.rect(x1 - 7, top + 1, x1 - 6, bottom - 2, scale(GLASS, light))
    # Destination sign: an amber LED band that steps along.
    for sx in range(x1 - 12, x1 - 4):
        on = (sx + frame) % 4 != 0   # 4 divides the 20-frame loop
        c.px(sx, top, SIGN if on else blend(SIGN, (0, 0, 0), 0.6))
    # Lights.
    c.px(x1, bottom - 2, HEADLIGHT if lk.night else scale((240, 236, 200), light))
    c.px(x0, bottom - 2, TAIL)
    if lk.night:
        for dx in range(1, 6):
            c.mix(x1 + dx, bottom - 2, HEADLIGHT, 0.5 / dx)
            c.mix(x1 + dx, bottom - 1, HEADLIGHT, 0.25 / dx)
    # Wheels with a spoke that turns.
    for cx in (x0 + 5, x1 - 5):
        for dx in range(-1, 2):
            for dy in range(0, 3):
                c.px(cx + dx, bottom + dy, TYRE)
        c.px(cx, bottom + 1, HUB)
        a = loop_phase(t, 4)
        sx, sy = round(math.cos(a)), round(math.sin(a))
        c.px(cx + sx, bottom + 1 + sy, scale((100, 100, 104), light))


def _weather(c, lk, t, frame, cond):
    if cond == "rain":
        drop = blend(lk.horizon, (210, 220, 235), 0.55)
        for k in range(26):
            x0 = noise(k * 17 + 3) * 64
            y = (noise(k * 41 + 9) * STRIP_H + loop_scroll(t, STRIP_H, 3)) % STRIP_H
            x = int(x0 - y * 0.4) % 64
            c.mix(x, int(y), drop, 0.7)
            c.mix(x + 1, int(y) - 1, drop, 0.35)
    elif cond == "snow":
        flake = (240, 242, 248) if not lk.night else (196, 200, 214)
        for k in range(22):
            y = (noise(k * 23 + 5) * STRIP_H + loop_scroll(t, STRIP_H, 1)) % STRIP_H
            sway = math.sin(loop_phase(t, 1, noise(k * 3))) * 1.5
            x = int(noise(k * 61 + 2) * 64 + sway) % 64
            c.px(x, int(y), flake)
    elif cond == "fog":
        swell = 0.08 * math.sin(loop_phase(t, 1))
        for y in range(STRIP_H):
            k = 0.18 + 0.5 * (1 - abs(y - 9) / 9) + swell
            for x in range(64):
                v = fbm(x / 16.0, y / 5.0, seed=11, period=4)
                c.mix(x, y, lk.fog_col, min(0.85, k * (0.6 + v)))


def _board(c):
    c.rect(0, BOARD_TOP, 63, 63, BOARD)
    c.hline(0, 63, BOARD_TOP, BOARD_EDGE)


class BusBoardScene(Scene):
    condition = "cloudy"
    night = False
    livery = "metro"
    native_size = (64, 64)
    default_frames = FRAMES
    default_delay_ms = DELAY_MS

    def render(self, canvas, t, frame):
        cond = self.condition
        lk = look(BY_NAME[BOARD_CONDITIONS[cond]], self.night)
        _sky(canvas, lk, t, cond)
        _skyline(canvas, lk)
        _street(canvas, lk, t)
        _bus(canvas, lk, t, frame, self.livery)
        _weather(canvas, lk, t, frame, cond)
        _board(canvas)


for _livery in LIVERIES:
    for _cond in BOARD_CONDITIONS:
        for _night in (False, True):
            register(type(
                f"BusBoard_{_livery}_{_cond}" + ("_night" if _night else "_day"),
                (BusBoardScene,),
                {
                    "name": variant_name(_cond, _night, _livery),
                    "description": f"bus board backdrop, {_livery} coach, {_cond}, "
                                   f"{'night' if _night else 'day'}",
                    "condition": _cond,
                    "night": _night,
                    "livery": _livery,
                },
            ))
