"""Elliott Bay backdrop, painted for a given weather `Look`.

Looking east across the bay at downtown Seattle: the Space Needle and Queen
Anne hill to the north (left), the downtown towers (Columbia Center, 1201 Third,
Two Union Square, Smith Tower), the Great Wheel on the waterfront, and Mount
Rainier to the south-east when the air is clear enough to see it.

Draw order, back to front:

    draw_sky(c, lk, t, frame)        gradient, sun / moon / stars, clouds, bolt
    draw_city(c, lk, t, frame)       mountain, hills, skyline
    draw_water(c, lk, t, frame)      bay surface, glitter, skyline reflection
    <subject>
    draw_weather(c, lk, t, frame)    rain / snow, fog banks, lightning flash

Every moving element completes a whole number of cycles per loop (see
canvas.loop_phase), so the variants loop without a seam.
"""

from __future__ import annotations

import math

from canvas import blend, fbm, loop_phase, loop_scroll, noise, vnoise
from scenes.weather import Look, scale

WATER_TOP = 34          # first row of water; the shoreline is the row above
SHORE = WATER_TOP - 1
HEIGHT = 64             # the scene is drawn for the Pixoo-64

SUN = (51, 7)
MOON = (50, 7)

BAYER4 = ((0, 8, 2, 10), (12, 4, 14, 6), (3, 11, 1, 9), (15, 7, 13, 5))


def dither(x, y) -> float:
    return (BAYER4[int(y) & 3][int(x) & 3] + 0.5) / 16


def expand(stops, n):
    """Resample a list of colour stops to `n` evenly spaced colours."""
    out = []
    for i in range(n):
        pos = i / (n - 1) * (len(stops) - 1)
        j = min(int(pos), len(stops) - 2)
        out.append(blend(stops[j], stops[j + 1], pos - j))
    return out


def ramp(stops, s, x, y):
    """Ordered-dithered lookup into a colour ramp: smooth gradients, few colours."""
    s = max(0.0, min(1.0, s))
    pos = s * (len(stops) - 1)
    i = int(pos)
    if i >= len(stops) - 1:
        return stops[-1]
    return stops[i + 1] if pos - i > dither(x, y) else stops[i]


def lum(col) -> float:
    return (col[0] * 0.3 + col[1] * 0.59 + col[2] * 0.11) / 255


def flash_level(lk: Look, frame: int) -> float:
    if not lk.cond.lightning:
        return 0.0
    return {20: 0.35, 21: 0.1, 23: 0.85, 24: 0.45, 25: 0.6, 26: 0.15}.get(frame, 0.0)


# -------------------------------------------------------------------- sky ----
def draw_sky(c, lk: Look, t, frame):
    cond = lk.cond
    stops = expand(lk.sky, 10)
    for y in range(WATER_TOP):
        s = (y / (WATER_TOP - 1)) ** 0.9
        for x in range(c.width):
            c.px(x, y, ramp(stops, s, x, y))

    if cond.celestial and not lk.night:
        _sun(c, lk)
    if cond.celestial and lk.night:
        _stars(c, lk, t)
        _moon(c, lk)

    if cond.clouds == "cumulus":
        _cumulus(c, lk, t)
    elif cond.clouds == "streaks":
        _streaks(c, lk, t)
    elif cond.clouds in ("overcast", "storm"):
        _overcast(c, lk, t)

    if cond.lightning:
        _bolt(c, lk, frame)


def _sun(c, lk):
    sx, sy = SUN
    glow = (255, 240, 206)
    for y in range(max(0, sy - 12), sy + 13):
        for x in range(sx - 12, sx + 13):
            d = math.hypot(x - sx, y - sy)
            if d < 12:
                c.mix(x, y, glow, ((1 - d / 12) ** 2) * 0.6)
    c.disc(sx, sy, 2.6, (255, 252, 236))
    c.disc(sx, sy, 1.4, (255, 255, 250))


def _moon(c, lk):
    mx, my = MOON
    for y in range(my - 7, my + 8):
        for x in range(mx - 7, mx + 8):
            d = math.hypot(x - mx, y - my)
            if d < 7:
                c.mix(x, y, (120, 128, 150), ((1 - d / 7) ** 2) * 0.35)
    c.disc(mx, my, 2.7, (232, 230, 214))
    for x, y in ((mx - 1, my - 1), (mx + 1, my), (mx, my + 1)):
        c.px(x, y, (204, 204, 192))
    # waning shadow on the left limb
    for y in range(my - 3, my + 4):
        for x in range(mx - 3, mx + 4):
            if (x - mx) ** 2 + (y - my) ** 2 <= 7.3 and (x - mx + 1.6) ** 2 + (y - my) ** 2 <= 5.0:
                if x - mx <= -2:
                    c.mix(x, y, lk.sky[1], 0.75)


def _stars(c, lk, t):
    for k in range(38):
        x = int(noise(k * 17 + 3) * c.width)
        y = int(noise(k * 17 + 5) ** 1.4 * 24)
        if math.hypot(x - MOON[0], y - MOON[1]) < 6:
            continue
        mag = 0.35 + noise(k * 17 + 7) * 0.65
        tw = 0.55 + 0.45 * math.sin(loop_phase(t, 1 + int(noise(k * 17 + 9) * 3), noise(k)))
        cur = c.get(x, y)
        if cur is not None:
            c.px(x, y, blend(cur, (236, 238, 255), mag * tw))


def _cloud_tone(lk, height_frac, x, y, edge_lit=0.0):
    """Shade a cloud pixel: lit crown, shadowed belly, dithered between."""
    stops = expand([lk.cloud_lo, blend(lk.cloud_lo, lk.cloud_hi, 0.55), lk.cloud_hi], 5)
    return ramp(stops, min(1.0, (1 - height_frac) * 1.1 + edge_lit), x, y)


def _noise_clouds(c, lk, t, cover, scroll, seed, y0, y1, scale_x, scale_y):
    """Soft fBm clouds: lit crowns, shadowed bellies, ragged dithered edges.

    The texture repeats every 64 px in x; `scroll` whole periods per loop keeps
    the seam invisible (0 holds the clouds still and only lets their edges boil).
    """
    period = round(64 / scale_x)
    assert abs(period * scale_x - 64) < 1e-9, "scale_x must divide the 64 px wrap"
    shift = t * 64 * scroll
    stops = expand([lk.cloud_lo, blend(lk.cloud_lo, lk.cloud_hi, 0.6), lk.cloud_hi], 6)
    thresh = 1 - cover

    def density(x, y):
        u = (x - shift) / scale_x
        v = y / scale_y
        n = fbm(u, v, seed, 4, period)
        # thinner toward the horizon and the zenith
        band = 1 - abs((y - (y0 + y1) / 2) / ((y1 - y0) / 2)) ** 2
        boil = 0.025 * math.sin(loop_phase(t, 1, vnoise(u * 3, v * 3, seed + 5, period * 3)))
        sun = math.hypot(x - SUN[0], (y - SUN[1]) * 1.4)
        clearing = max(0.0, 1 - sun / 11) * 0.22 if lk.cond.celestial else 0.0
        return n * (0.55 + 0.45 * band) + boil - thresh * 0.75 - clearing

    for y in range(y0, y1 + 1):
        for x in range(c.width):
            d = density(x, y)
            if d <= 0:
                continue
            if d < 0.035 and dither(x, y) > 0.5:
                continue
            above = density(x, y - 1.5)
            below = density(x, y + 1.5)
            tone = 0.55 + (d - below) * 5 - (above - d) * 2 + d * 1.2
            col = ramp(stops, tone, x, y)
            sky = c.get(x, y)
            c.px(x, y, blend(sky, col, min(1.0, 0.45 + d * 6)))


def _cumulus(c, lk, t):
    _noise_clouds(c, lk, t, cover=0.47, scroll=0, seed=11, y0=1, y1=27,
                  scale_x=16, scale_y=6)


def _streaks(c, lk, t):
    """Wind-torn stratocumulus racing across the sky, one width per loop."""
    _noise_clouds(c, lk, t, cover=0.44, scroll=1, seed=23, y0=1, y1=26,
                  scale_x=64 / 3, scale_y=3.2)


def _overcast(c, lk, t):
    """A full deck: static large rolls with slow drifting detail."""
    storm = lk.cond.clouds == "storm"
    stops = expand([lk.cloud_lo, lk.cloud_hi], 6)
    for y in range(0, WATER_TOP):
        depth = y / WATER_TOP
        squash = 1 + depth * 2.2
        for x in range(c.width):
            u = x * squash / 64
            v = (math.sin(u * 2 * math.pi * 1.3 + y * 0.42 + 0.6) * 0.45
                 + math.sin(u * 2 * math.pi * 2.9 - y * 0.75 + 2.0) * 0.25
                 + math.sin(loop_phase(t, 1, u * 4.1) + y * 0.9) * 0.22
                 + math.sin(loop_phase(t, 1, u * 6.3 + 0.3) - y * 1.4) * 0.12)
            # rolls: bright crowns, darker bellies
            roll = math.sin(y * (0.55 + depth * 0.5) + v * 1.6)
            s = 0.5 + v * 0.35 + roll * 0.22
            if storm:
                s = s * 0.75 - 0.05
            cloud = ramp(stops, s, x, y)
            if lk.cond.fog:
                cloud = blend(cloud, lk.horizon, 0.7)   # the deck is down on the water
            sky = c.get(x, y)
            # the deck thins toward the horizon, where the sky gradient shows
            c.px(x, y, blend(cloud, sky, max(0.0, depth - 0.55) * 1.3))
    if storm:
        # rain shafts hanging below the cloud base
        for k in range(4):
            x0 = 6 + k * 16 + noise(k * 7) * 6
            for y in range(12, WATER_TOP):
                slant = (y - 12) * 0.35
                for dx in range(-3, 4):
                    a = (1 - abs(dx) / 4) * 0.22 * ((y - 12) / 22)
                    c.mix(x0 + dx - slant, y, lk.cloud_lo, a)


BOLT = [(23, 7), (22, 10), (24, 13), (21, 17), (22, 20), (19, 24), (20, 27), (18, 31)]
BRANCH = [(21, 17), (25, 20), (26, 24)]


def _bolt(c, lk, frame):
    lvl = flash_level(lk, frame)
    if lvl < 0.3:
        return
    core = (250, 250, 255)
    halo = (170, 180, 240)
    for path in (BOLT, BRANCH):
        for (x0, y0), (x1, y1) in zip(path, path[1:]):
            c.line(x0 + 1, y0, x1 + 1, y1, blend(c.get(x0, y0) or halo, halo, 0.6))
            c.line(x0, y0, x1, y1, core)


# ------------------------------------------------------------------- city ----
# (x0, x1, top row, shape, base colour). Columbia Center is the tall dark
# stepped tower; 1201 Third wears the pointed crown; Smith Tower is the small
# white pyramid at the south end.
CONCRETE = (178, 172, 162)
GLASS = (84, 100, 116)
BLACK_GLASS = (50, 56, 68)
TERRA = (226, 220, 206)
BUILDINGS = [
    (16, 18, 28, "flat", CONCRETE),
    (19, 21, 25, "flat", GLASS),
    (22, 24, 27, "flat", CONCRETE),
    (25, 26, 23, "flat", GLASS),
    (27, 29, 21, "notch", CONCRETE),      # Two Union Square
    (30, 32, 18, "crown", TERRA),         # 1201 Third Avenue
    (33, 34, 19, "slant", GLASS),         # Rainier Square Tower
    (35, 38, 15, "step", BLACK_GLASS),    # Columbia Center
    (39, 41, 22, "flat", GLASS),          # Seattle Municipal Tower
    (42, 43, 24, "pyramid", TERRA),       # Smith Tower
    (44, 46, 28, "flat", CONCRETE),
]
WHEEL = (51, 29, 3)


def _haze(lk: Look, col, extra=0.0):
    return blend(lk.lit(col), lk.horizon, min(0.97, lk.cond.haze + extra))


def _building_shape(x0, x1, top, shape):
    """Yield (x, y) cells of one building silhouette down to the shoreline."""
    for x in range(x0, x1 + 1):
        ytop = top
        if shape == "notch" and x0 < x < x1:
            ytop = top + 1
        elif shape == "crown":
            mid = (x0 + x1) / 2
            ytop = top + 1 + int(abs(x - mid) * 1.6)
        elif shape == "slant":
            ytop = top + (x - x0)
        elif shape == "step":
            ytop = top + (0 if x0 < x < x1 else 2) + (1 if x == x0 else 0)
        elif shape == "pyramid":
            ytop = top + 2
        for y in range(ytop, SHORE + 1):
            yield x, y
    if shape == "crown":
        c = (x0 + x1) // 2
        yield c, top
        yield c, top - 1
    if shape == "pyramid":
        yield x0, top + 1
        yield x1, top + 1
        yield x0 + (1 if x1 > x0 else 0), top
        yield x0 + (1 if x1 > x0 else 0), top - 1


def draw_city(c, lk: Look, t, frame):
    cond = lk.cond
    night = lk.night
    snow = cond.precip == "snow"

    if cond.rainier:
        _rainier(c, lk)

    # hills behind the city: Queen Anne to the north, Capitol / First Hill east
    hill = (52, 72, 66)
    for x in range(c.width):
        qa = 26 + (abs(x - 9) / 11) ** 2 * 3 if x < 22 else 99
        ridge = 29 + math.sin(x * 0.21 + 1.0) * 1.0 + math.sin(x * 0.07) * 0.8
        top = int(min(qa, ridge))
        for y in range(top, SHORE + 1):
            col = _haze(lk, hill, 0.12) if not night else blend((10, 13, 16), lk.horizon, 0.22 + cond.haze * 0.5)
            if snow and y == top:
                col = _haze(lk, (230, 234, 240), 0.1)
            c.px(x, y, col)
        if night and noise(x * 29 + 1) > 0.86:
            c.px(x, top + 2 + int(noise(x * 31) * 2), blend((200, 170, 120), lk.horizon, 0.45 + cond.haze * 0.5))

    _needle(c, lk, t, frame)

    for x0, x1, top, shape, base in BUILDINGS:
        cells = list(_building_shape(x0, x1, top, shape))
        tops = {}
        for x, y in cells:
            tops[x] = min(tops.get(x, 99), y)
        for x, y in cells:
            col = base
            if not night:
                if x == x1:
                    col = scale(col, 1.12)        # sun-side face
                elif x == x0:
                    col = scale(col, 0.82)
                if base in (GLASS, BLACK_GLASS) and y % 2 == 0:
                    col = scale(col, 0.9)
            if snow and y == tops[x]:
                col = (236, 240, 246)
            if night:
                # silhouettes sit darker than the sky glow behind them
                col = blend(scale(base, 0.09), lk.horizon, cond.haze * 0.55 + cond.fog * 0.3)
                if x == x1:
                    col = scale(col, 1.25)
            else:
                col = _haze(lk, col, 0.0)
            c.px(x, y, col)
            if night and y > tops[x] + 1 and y % 2 == 0 and y < SHORE - 1:
                r = noise(x * 131 + y * 17 + x0)
                if r > 0.66:
                    warm = (232, 196, 128) if r > 0.84 else (170, 190, 214)
                    c.px(x, y, blend(warm, col, 0.25 + cond.haze * 0.6))
        # aviation light on the tallest towers, blinking twice per loop
        if night and shape in ("step", "crown") and math.sin(loop_phase(t, 2)) > 0:
            c.px((x0 + x1) // 2, min(tops.values()) - (1 if shape == "crown" else 0) - 1,
                 blend((255, 40, 30), lk.horizon, cond.haze * 0.6))

    _wheel(c, lk, t)

    # waterfront: piers and low warehouses along the shore
    for x in range(c.width):
        if 13 <= x <= 47 or x >= 55:
            hgt = 1 + (1 if noise(x * 7 + 3) > 0.5 else 0)
            for y in range(SHORE - hgt + 1, SHORE + 1):
                c.px(x, y, _haze(lk, (96, 92, 88), -0.05))
            if night and noise(x * 5 + 9) > 0.6:
                c.px(x, SHORE, blend((250, 210, 140), lk.horizon, cond.haze * 0.6))


def _rainier(c, lk):
    peak = 55
    snow = (238, 242, 248)
    shade = (176, 188, 210)
    rock = (92, 108, 120)
    for x in range(34, c.width):
        d = abs(x - peak)
        top = 18 + d ** 1.2 * 0.5 + (0.6 if d < 2 else 0)
        top += (noise(x * 11) - 0.5) * 0.8
        for y in range(int(top), SHORE + 1):
            snowline = 27 + noise(x * 3 + 1) * 2
            if y > snowline:
                col = rock
            else:
                col = shade if x < peak - 1 or (x < peak + 2 and y > top + 2) else snow
                if (x * 3 + y * 5) % 11 == 0 and y > top + 1:
                    col = blend(col, rock, 0.35)   # ridges and glaciers
            if lk.night:
                col = scale(col, 0.5)
            c.px(x, y, _haze(lk, col, 0.22))


def _needle(c, lk, t, frame):
    x = 9
    night = lk.night
    struct = (206, 208, 212)
    shadow = (150, 154, 162)
    halo = (214, 216, 220)
    snow = lk.cond.precip == "snow"

    def put(px, py, col, extra=0.0):
        c.px(px, py, _haze(lk, col if not night else scale(col, 0.62), extra))

    # tripod legs and core
    for (x0, y0), (x1, y1) in (((6, SHORE), (8, 22)), ((12, SHORE), (10, 22))):
        c.line(x0, y0, x1, y1, _haze(lk, shadow if not night else scale(shadow, 0.6)))
    for y in range(20, SHORE + 1):
        put(x, y, struct)
    put(x + 1, 25, shadow)
    put(x - 1, 25, shadow)
    # halo (saucer) and roof, spire
    for px in range(x - 4, x + 5):
        put(px, 18, halo if not snow else (240, 244, 250))
    for px in range(x - 3, x + 4):
        put(px, 19, shadow)
    for px in range(x - 2, x + 3):
        put(px, 17, struct)
    put(x - 1, 20, shadow)
    put(x + 1, 20, shadow)
    for py in range(12, 17):
        put(x, py, struct)
    if night:
        for px in range(x - 3, x + 4):
            c.px(px, 18, blend((248, 230, 186), lk.horizon, lk.cond.haze * 0.7 + (0.35 if abs(px - x) == 3 else 0)))
        c.px(x, 19, blend((255, 240, 200), lk.horizon, lk.cond.haze * 0.7))
        if math.sin(loop_phase(t, 2, 0.25)) > 0:
            c.px(x, 11, blend((255, 50, 40), lk.horizon, lk.cond.haze * 0.5))


WHEEL_RIM = [(0, -3), (1, -3), (2, -2), (3, -1), (3, 0), (3, 1), (2, 2), (1, 3), (0, 3),
             (-1, 3), (-2, 2), (-3, 1), (-3, 0), (-3, -1), (-2, -2), (-1, -3)]


def _wheel(c, lk, t):
    """The Great Wheel on Pier 57: a clean rim on an A-frame; LED rim at night."""
    cx, cy, _ = WHEEL
    night = lk.night
    leg = _haze(lk, (120, 122, 128)) if not night else blend((20, 22, 28), lk.horizon, 0.3)
    c.line(cx, cy, cx - 2, SHORE, leg)
    c.line(cx, cy, cx + 2, SHORE, leg)
    chase = int(t * len(WHEEL_RIM) * 2)
    for i, (dx, dy) in enumerate(WHEEL_RIM):
        if night:
            on = (i - chase) % len(WHEEL_RIM) < 3
            col = (255, 255, 255) if on else (120, 170, 255)
            c.px(cx + dx, cy + dy, blend(col, lk.horizon, lk.cond.haze * 0.85))
        else:
            c.px(cx + dx, cy + dy, _haze(lk, (232, 234, 238)))
    c.px(cx, cy, _haze(lk, (200, 202, 208)) if not night else blend((200, 220, 255), lk.horizon, 0.3))


# ------------------------------------------------------------------ water ----
def wave_value(x, y, t, wind):
    """The surface pattern at (x, y): -1 trough .. 1 crest. Scrolls left (the
    vessel is heading right), completing whole cycles per loop."""
    s = (y - WATER_TOP) / (HEIGHT - WATER_TOP)
    lam = 5 + s * 30
    cyc = 1 if wind < 0.6 else 2
    ph = noise(y * 7 + 1) * 6.283 + y * 0.6
    return (math.sin(loop_phase(t, cyc, x / lam) + ph) * 0.62
            + math.sin(loop_phase(t, cyc * 2, x / (lam * 0.47)) + ph * 1.7) * 0.38)


def draw_water(c, lk: Look, t, frame):
    cond = lk.cond
    wind = cond.wind
    stops = expand([lk.water_far, lk.water_near], 7)
    hi_cut = 0.78 - wind * 0.2
    for y in range(WATER_TOP, c.height):
        s = (y - WATER_TOP) / (c.height - WATER_TOP)
        for x in range(c.width):
            base = ramp(stops, s ** 0.75, x, y)
            v = wave_value(x, y, t, wind)
            col = base
            if v > hi_cut:
                col = blend(base, lk.wave_hi, 0.28 + s * 0.25 + wind * 0.1)
                if wind > 0.6 and v > 0.95 and s > 0.2 and noise(x * 13 + y * 7 + frame // 2) > 0.55:
                    col = blend(lk.wave_hi, (255, 255, 255), 0.5)
            elif v < -0.72:
                col = blend(base, lk.wave_lo, 0.55)
            c.px(x, y, col)

    _reflect_skyline(c, lk, t, frame)

    if cond.celestial:
        _glitter(c, lk, t, frame)


def _reflect_skyline(c, lk, t, frame):
    calm = 1 - lk.cond.wind * 0.65
    for y in range(WATER_TOP, WATER_TOP + 16):
        src_y = SHORE - (y - WATER_TOP)
        k = y - WATER_TOP
        wob = math.sin(loop_phase(t, 1, k * 0.13) + k * 1.1) * (0.6 + lk.cond.wind * 1.6)
        for x in range(c.width):
            src = c.get(x + round(wob), src_y)
            if src is None:
                continue
            if lk.night and lum(src) > 0.45 and src_y > 12:
                # lights stretch into broken vertical streaks
                if noise(x * 37 + y * 11 + frame // 2) > 0.35:
                    c.mix(x, y, src, (0.75 - k * 0.04) * calm)
                continue
            c.mix(x, y, src, max(0.0, 0.42 - k * 0.03) * calm)


def _glitter(c, lk, t, frame):
    sx = SUN[0] if not lk.night else MOON[0]
    col = (255, 246, 214) if not lk.night else (206, 210, 204)
    for y in range(WATER_TOP, c.height):
        s = (y - WATER_TOP) / (c.height - WATER_TOP)
        w = 1.5 + s * 7
        for x in range(int(sx - w), int(sx + w) + 1):
            v = wave_value(x, y, t, lk.cond.wind)
            fall = 1 - abs(x - sx) / w
            if v > 0.55 - fall * 0.3:
                c.mix(x, y, col, (0.45 + fall * 0.5) * (0.55 if lk.night else 1.0))


# ---------------------------------------------------------------- weather ----
def draw_weather(c, lk: Look, t, frame):
    cond = lk.cond
    if cond.precip in ("drizzle", "rain", "downpour"):
        _rain(c, lk, t, frame)
    elif cond.precip == "snow":
        _snow(c, lk, t)
    if cond.fog:
        _fog_banks(c, lk, t)
    lvl = flash_level(lk, frame)
    if lvl:
        for y in range(c.height):
            k = lvl * (0.55 if y < WATER_TOP else 0.28)
            for x in range(c.width):
                c.mix(x, y, (214, 220, 255), k)


def _rain(c, lk, t, frame):
    kind = lk.cond.precip
    n, ln, cyc, alpha = {"drizzle": (34, 1, 2, 0.35),
                         "rain": (64, 3, 3, 0.45),
                         "downpour": (96, 4, 4, 0.5)}[kind]
    slant = lk.cond.wind * 0.55
    streak = blend(lk.horizon, (255, 255, 255), 0.35 if not lk.night else 0.15)
    for k in range(n):
        near = noise(k * 23 + 1)
        L = ln + (1 if near > 0.7 else 0)
        y = loop_scroll(t, 70, cyc + (1 if near > 0.7 else 0), noise(k * 23 + 2) * 70) - 4
        x0 = noise(k * 23 + 3) * (c.width + 20)
        for i in range(L + 1):
            yy = y + i
            xx = (x0 - (yy * slant)) % (c.width + 20) - 10
            c.mix(xx, yy, streak, alpha * (0.6 + near * 0.6))
    # rings where drops land on the water
    for k in range({"drizzle": 6, "rain": 12, "downpour": 20}[kind]):
        x = int(noise(frame * 97 + k * 13) * c.width)
        y = WATER_TOP + 3 + int(noise(frame * 89 + k * 7) ** 0.7 * (c.height - WATER_TOP - 4))
        c.mix(x, y, streak, 0.55)
        if y > 50 and kind != "drizzle":
            c.mix(x - 1, y, streak, 0.25)
            c.mix(x + 1, y, streak, 0.25)


def _snow(c, lk, t):
    flake = (246, 248, 252) if not lk.night else (210, 212, 222)
    for k in range(70):
        near = noise(k * 29 + 1)
        y = loop_scroll(t, 68, 1, noise(k * 29 + 2) * 68) - 2
        x = (noise(k * 29 + 3) * c.width
             + math.sin(loop_phase(t, 1 + int(near * 2), noise(k * 29 + 4))) * (0.8 + near * 1.4))
        c.mix(x, y, flake, 0.5 + near * 0.5)
        if near > 0.85:
            c.mix(x + 1, y, flake, 0.6)
            c.mix(x, y + 1, flake, 0.6)


def _fog_banks(c, lk, t):
    dens = lk.cond.fog
    for y in range(c.height):
        if y < WATER_TOP:
            base = 0.18 + (y / WATER_TOP) * 0.35
        else:
            base = 0.5 - (y - WATER_TOP) / (c.height - WATER_TOP) * 0.32
        for x in range(c.width):
            drift = (math.sin(loop_phase(t, 1, x / 48) + y * 0.33) * 0.5
                     + math.sin(loop_phase(t, 1, x / 29 + 0.4) - y * 0.21) * 0.3)
            a = max(0.0, min(0.9, (base + drift * 0.18) * dens))
            if a > dither(x, y) * 0.12:
                c.mix(x, y, lk.fog_col, a)
