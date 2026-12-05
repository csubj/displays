"""Special (manual) ferry conditions: rare, silly and supernatural events.

These have no WMO code, so displayd never picks them from a forecast; they are
shown only when someone triggers one explicitly. Each is drawn on top of the
ordinary ferry scene through four hooks that `FerryScene.render` calls:

    backdrop(c, lk, t, frame)        after the sky and skyline, before the water
    water(c, lk, t, frame)           after the water, before the vessel
    vessel(L, lk, t, frame) -> alpha recolour the vessel layer; return the
                                     opacity it is composited with (1 = solid)
    front(c, lk, t, frame, wl)       last, over everything

Every effect has a day and a night look (check `lk.night`), and every moving
part is driven by `t` through loop-safe helpers so the 40-frame loop has no seam.
"""

from __future__ import annotations

import math

from canvas import blend, fbm, loop_phase, loop_scroll, noise
from scenes import holidays
from scenes.sound import SHORE, WATER_TOP, wave_value


def _phase(t, k, cycles=1):
    """0..1 position of particle `k` that wraps exactly at the loop seam."""
    return (t * cycles + noise(k * 7 + 3)) % 1.0


# ---------------------------------------------------------------- meteors ----
_METEORS = 6
_M_SPEED = 60          # pixels along the path per cycle
_M_DX, _M_DY = -0.68, 0.72


def _meteor_pos(k, p):
    sx = 44 + noise(k * 31 + 1) * 58
    return sx + _M_DX * _M_SPEED * p, -4 + _M_DY * _M_SPEED * p


def _impact_p():
    return (WATER_TOP + 4) / (_M_DY * _M_SPEED)


def meteors_backdrop(c, lk, t, frame):
    night = lk.night
    head = (240, 246, 255) if night else (255, 232, 160)
    hot = (255, 176, 80) if night else (255, 140, 40)
    tail = (110, 60, 150) if night else (120, 112, 108)    # night ion glow, day smoke
    imp = _impact_p()
    for k in range(_METEORS):
        p = (t + k / _METEORS + noise(k) * 0.05) % 1.0
        if p > imp:
            continue
        hx, hy = _meteor_pos(k, p)
        for i in range(18, 0, -1):
            tx, ty = hx - _M_DX * i, hy - _M_DY * i
            if ty >= WATER_TOP:
                continue
            f = i / 18
            col = blend(hot, tail, f)
            c.mix(tx, ty, col, (1 - f) * (0.95 if night else 0.85))
            if i < 9:
                c.mix(tx + 1, ty, col, (1 - f) * 0.5)
        if hy < WATER_TOP:
            c.disc(hx, hy, 1.6, hot)
            c.disc(hx, hy, 0.8, head)
            if night:     # the sky lights up around a bright head
                for dy in range(-4, 5):
                    for dx in range(-4, 5):
                        d = math.hypot(dx, dy)
                        if 1.5 < d < 4.5 and hy + dy < WATER_TOP:
                            c.mix(hx + dx, hy + dy, (180, 160, 220), 0.18 * (1 - d / 4.5))
    if night:     # faint fast shooting stars far away
        for k in range(3):
            p = _phase(t, 50 + k, 2)
            if p < 0.3:
                x = 10 + noise(k * 9) * 40 - p * 40
                y = 2 + noise(k * 5) * 10 + p * 14
                c.mix(x, y, (230, 236, 255), 0.8)
                c.mix(x + 1, y - 1, (230, 236, 255), 0.4)


def meteors_front(c, lk, t, frame, wl):
    imp = _impact_p()
    spray = (255, 210, 140) if lk.night else (236, 244, 248)
    glow = (255, 120, 40)
    for k in range(_METEORS):
        p = (t + k / _METEORS + noise(k) * 0.05) % 1.0
        if p <= imp:
            continue
        x, _ = _meteor_pos(k, imp)
        q = (p - imp) / (1 - imp)          # 0..1 across the splash
        y0 = WATER_TOP + 4
        h = int(9 * math.sin(q * math.pi))
        for dy in range(h):
            for dx in (-1, 0, 1):
                if noise(int(x) * 3 + dx * 7 + dy * 11 + frame) > 0.35:
                    c.mix(x + dx * (1 + dy * 0.25), y0 - dy, spray, 0.8 - dy * 0.06)
        r = 1 + q * 6
        for a in range(16):
            ang = a / 16 * 2 * math.pi
            c.mix(x + math.cos(ang) * r, y0 + math.sin(ang) * r * 0.3, spray, 0.6 * (1 - q))
        if lk.night:
            c.disc(x, y0, 2.5 * (1 - q) + 0.5, blend(glow, spray, q))


# ----------------------------------------------------------- lake of fire ----
_LAVA_DAY = [(90, 16, 8), (168, 38, 10), (226, 96, 20), (255, 180, 56), (255, 236, 150)]
_LAVA_NIGHT = [(36, 4, 4), (120, 18, 8), (214, 70, 12), (255, 160, 36), (255, 238, 150)]


def _ramp(stops, s):
    s = max(0.0, min(0.999, s))
    pos = s * (len(stops) - 1)
    i = int(pos)
    return blend(stops[i], stops[i + 1], pos - i)


def fire_water(c, lk, t, frame):
    stops = _LAVA_NIGHT if lk.night else _LAVA_DAY
    crust = (34, 14, 12) if lk.night else (58, 28, 22)
    scroll = loop_scroll(t, 16, 1)
    for y in range(WATER_TOP, c.height):
        s = (y - WATER_TOP) / (c.height - WATER_TOP)
        for x in range(c.width):
            heat = fbm((x + scroll) * 0.25, y * 0.45, seed=5, period=4)
            heat = heat * 0.75 + s * 0.25
            v = wave_value(x, y, t, 0.35)
            col = _ramp(stops, heat)
            if v < -0.6:
                col = blend(col, crust, 0.65)
            elif v > 0.85:
                col = blend(col, stops[-1], 0.5)
            c.px(x, y, col)
    # bubbles swell and pop
    for k in range(9):
        p = _phase(t, k + 20, 1)
        bx = 2 + noise(k * 13) * 60
        by = WATER_TOP + 2 + noise(k * 17) * (c.height - WATER_TOP - 4)
        if p < 0.75:
            c.disc(bx, by, 0.6 + p * 1.6, stops[-2])
            c.px(bx, by - 1, stops[-1])
        elif p < 0.9:
            for a in range(6):
                ang = a / 6 * 2 * math.pi
                c.mix(bx + math.cos(ang) * 2.5, by + math.sin(ang) * 1.5 - 1, stops[-1], 0.7)


def fire_front(c, lk, t, frame, wl):
    stops = _LAVA_NIGHT if lk.night else _LAVA_DAY
    # flames licking up along the bottom edge and at the hull
    for x in range(c.width):
        base = c.height - 1 if (x < 6 or x > 57) else wl + 3
        h = (math.sin(loop_phase(t, 3, x * 0.13)) * 0.5 + 0.5) * 3 + noise(x * 7 + frame) * 2.5
        if x < 6 or x > 57:
            h += 2
        for dy in range(int(h)):
            f = dy / max(1.0, h)
            c.mix(x, base - dy, _ramp(stops, 0.95 - f * 0.6), 0.85 - f * 0.4)
    # embers drifting up into the smoke
    ember = (255, 200, 90) if lk.night else (255, 150, 50)
    for k in range(22):
        y = SHORE + 20 - loop_scroll(t, 56, 1, noise(k * 5) * 56)
        x = noise(k * 11) * 64 + math.sin(loop_phase(t, 2, noise(k))) * 1.5
        c.mix(x, y, ember, 0.9 if lk.night else 0.65)


# ------------------------------------------------------------- UFO attack ----
def _saucer(t):
    return 32 + math.sin(loop_phase(t, 1)) * 7, 8 + math.sin(loop_phase(t, 2)) * 1.2


def ufo_front(c, lk, t, frame, wl):
    night = lk.night
    sx, sy = _saucer(t)
    beam = (150, 255, 170)
    top = sy + 3
    bottom = wl - 19
    # tractor beam: a widening cone down onto the ferry, with drifting bands
    for y in range(int(top), bottom + 1):
        f = (y - top) / max(1.0, bottom - top)
        half = 2.5 + f * 10
        band = 0.5 + 0.5 * math.sin(loop_phase(t, 4, -y * 0.08))
        a = (0.22 if not night else 0.34) + band * 0.12
        for x in range(int(sx - half), int(sx + half) + 1):
            edge = abs(x - sx) / half
            c.mix(x, y, beam, a * (1 - edge ** 3))
    if night:     # the beam lights the deck it hits
        for x in range(int(sx - 12), int(sx + 13)):
            for y in range(bottom, bottom + 6):
                c.mix(x, y, beam, 0.18)
    # abductees: a car and a cow rising up the beam, spinning slowly
    for k, kind in enumerate(("car", "cow")):
        p = _phase(t, 90 + k, 1)
        y = bottom - p * (bottom - top - 2)
        x = sx + math.sin(loop_phase(t, 2, k * 0.5)) * 3 - 2
        flip = (frame // 5 + k) % 2
        if kind == "car":
            col = (150, 40, 40) if not night else (110, 50, 60)
            c.hline(x, x + 3, y, col)
            c.hline(x + 1, x + 2, y - 1, blend(col, (200, 220, 240), 0.5))
            c.px(x + (0 if flip else 3), y + 1, (30, 30, 30))
        else:
            white, black = ((240, 240, 236), (30, 30, 30)) if not night else ((190, 210, 196), (24, 30, 28))
            c.hline(x, x + 3, y, white)
            c.px(x + 1 + flip, y, black)
            c.px(x + (4 if not flip else -1), y - 1, white)       # head
            c.px(x, y + 1, white)
            c.px(x + 3, y + 1, white)
    # laser zaps into the bay
    for f0, tx in ((10, 6), (27, 58)):
        if f0 <= frame < f0 + 3:
            hit = (tx, WATER_TOP + 12)
            col = (255, 60, 60) if frame == f0 + 2 else (255, 200, 200)
            c.line(sx + (tx - sx) * 0.1, sy + 2, hit[0], hit[1], col)
            c.disc(hit[0], hit[1], 1.5 + (frame - f0), (255, 160, 120))
    # the saucer: hull, dome, a ring of chasing lights
    hull = (172, 178, 190) if not night else (84, 90, 106)
    shade = (110, 116, 128) if not night else (46, 50, 62)
    for dy in (-1, 0, 1, 2):
        w = {-1: 5, 0: 8, 1: 7, 2: 4}[dy]
        c.hline(sx - w, sx + w, sy + dy, hull if dy <= 0 else shade)
    dome = (150, 220, 232) if not night else (120, 255, 200)
    c.disc(sx, sy - 2, 2.2, dome)
    c.px(sx - 1, sy - 3, (240, 255, 255))
    lights = [(255, 80, 80), (255, 220, 60), (80, 255, 120), (80, 180, 255), (255, 120, 255)]
    for i in range(5):
        lx = sx - 6 + i * 3
        on = (i + frame // 2) % 5
        col = lights[on] if (night or on % 2 == 0) else blend(lights[on], hull, 0.5)
        c.px(lx, sy, col)
        if night:
            c.mix(lx, sy + 1, col, 0.4)


# ----------------------------------------------------------------- kraken ----
# (base x, base y, height, sway cycles, curl direction)
_TENTACLES = [(3, 64, 36, 1, 1), (14, 64, 24, 2, -1), (49, 64, 26, 1, 1),
              (60, 64, 38, 2, -1), (24, 57, 22, 1, 1), (40, 57, 20, 2, -1)]


def kraken_front(c, lk, t, frame, wl):
    night = lk.night
    skin = (150, 58, 128) if not night else (96, 34, 96)
    belly = (214, 120, 170) if not night else (150, 70, 150)
    sucker = (238, 190, 214) if not night else (210, 140, 240)
    for k, (bx, by, height, cyc, curl) in enumerate(_TENTACLES):
        rise = 0.75 + 0.25 * math.sin(loop_phase(t, 1, k * 0.21))
        H = height * rise
        n = int(H * 2)
        prev = None
        for i in range(n + 1):
            s = i / n
            sway = math.sin(loop_phase(t, cyc, k * 0.37) + s * 3.2) * (1 + s * 4)
            x = bx + sway
            y = by - s * H
            if s > 0.75:     # the tip curls over
                a = (s - 0.75) / 0.25 * math.pi * 1.4
                x += curl * math.sin(a) * 3
                y += (1 - math.cos(a)) * 2.2
            r = 2.6 * (1 - s) + 0.6
            c.disc(x, y, r, skin)
            c.px(x - curl * r * 0.5, y, belly)
            if i % 4 == 2 and r > 0.9:
                c.px(x - curl * r, y, sucker)
            prev = (x, y)
        if prev and night:
            c.mix(prev[0], prev[1], sucker, 0.6)
    # one eye surfaces off the bow and blinks
    ex, ey = 57, WATER_TOP + 3
    c.disc(ex, ey, 2.6, skin)
    blink = frame in (30, 31)
    if not blink:
        c.disc(ex, ey, 1.6, (255, 220, 60) if not night else (255, 240, 90))
        c.px(ex, ey - 1, (10, 10, 10))
        c.px(ex, ey, (10, 10, 10))
        c.px(ex, ey + 1, (10, 10, 10))
    else:
        c.hline(ex - 2, ex + 2, ey, belly)


# ------------------------------------------------------------ rubber duck ----
def duck_water(c, lk, t, frame):
    night = lk.night
    yel = (255, 214, 40) if not night else (196, 160, 52)
    yel_sh = (222, 166, 18) if not night else (140, 108, 34)
    beak = (255, 128, 24) if not night else (206, 96, 30)
    rim = (240, 236, 210)
    bob = math.sin(loop_phase(t, 2)) * 1.0
    tilt = math.sin(loop_phase(t, 1)) * 0.6
    cx, base = 44, WATER_TOP + 1 + bob
    pix = {}

    def put(x, y, col):
        pix[(int(round(x)), int(round(y)))] = col

    for y in range(int(base - 9), int(base) + 1):          # body
        for x in range(cx - 13, cx + 12):
            dx = (x - cx) / 12.5
            dy = (y - base + 1) / 8.5
            if dx * dx + dy * dy <= 1.0 and y <= base:
                put(x, y, yel_sh if dy > 0.1 or dx < -0.6 else yel)
    for k in range(5):                                      # tail
        put(cx - 13 + k * 0.4, base - 8 - k, yel)
        put(cx - 12 + k * 0.4, base - 7 - k, yel_sh)
    hx, hy = cx + 7, round(base - 14 + tilt)                      # head
    for y in range(int(hy - 6), int(hy) + 6):
        for x in range(int(hx - 6), int(hx) + 6):
            if (x - hx) ** 2 + (y - hy) ** 2 <= 30:
                put(x, y, yel if x >= hx - 3 else yel_sh)
    for x in range(int(hx + 5), int(hx + 10)):              # beak
        put(x, hy + 1, beak)
        put(x, hy + 2, blend(beak, (0, 0, 0), 0.2))
        if x < hx + 8:
            put(x, hy, beak)
    put(hx + 2, hy - 2, (10, 10, 12))                       # eye
    put(hx + 2, hy - 3, (255, 255, 255) if not night else (210, 210, 200))
    if night:                                               # moonlit rim
        for (x, y), col in list(pix.items()):
            if (x + 1, y - 1) not in pix:
                pix[(x, y)] = blend(col, rim, 0.45)
    for (x, y), col in pix.items():
        if y < WATER_TOP:
            c.px(x, y, col)
        else:
            c.mix(x, y, col, 0.6)
    for (x, y), col in pix.items():                         # reflection
        ry = 2 * int(base) - y + 1
        if WATER_TOP <= ry < WATER_TOP + 10 and noise(x * 7 + ry * 3 + frame // 2) > 0.3:
            c.mix(x + math.sin(ry + loop_phase(t, 2)) * 0.8, ry, col, 0.35)
    for x in range(cx - 14, cx + 13):                       # ripple ring
        if noise(x * 5 + frame // 3) > 0.4:
            c.mix(x, base + 1, (230, 240, 240) if not night else (120, 130, 130), 0.5)


# ------------------------------------------------------- Rainier erupts ----
_CRATER = (55, 18)


def eruption_backdrop(c, lk, t, frame):
    night = lk.night
    cx, cy = _CRATER
    ash_lo, ash_hi = ((52, 46, 46), (118, 108, 102)) if not night else ((30, 22, 24), (74, 50, 46))
    under = (230, 90, 30)
    rise = loop_scroll(t, 8, 1)
    for y in range(0, cy + 1):
        h = cy - y
        center = cx - h * 0.7
        half = 2 + h * 0.8
        for x in range(int(center - half - 2), int(center + half + 3)):
            d = abs(x - center) / half
            den = fbm((y + rise) * 0.25, x * 0.3, seed=11, period=2)
            a = (1.25 - d) * (0.8 + den * 0.7)
            if a <= 0.15:
                continue
            col = blend(ash_lo, ash_hi, den)
            if night:
                col = blend(col, under, max(0.0, 0.55 - h * 0.04) + den * 0.1)
            c.mix(x, y, col, min(1.0, a))
    # crater glow and lava rivers down the flanks
    glow = (255, 120, 30)
    for dy in range(-5, 6):
        for dx in range(-6, 7):
            d = math.hypot(dx, dy)
            if d < 6:
                c.mix(cx + dx, cy + dy, glow, (1 - d / 6) ** 2 * (0.7 if night else 0.4))
    pulse = 0.5 + 0.5 * math.sin(loop_phase(t, 2))
    for side in (-1, 1):
        for i in range(10):
            x = cx + side * (i + 1)
            top = 18 + (i + 1) ** 1.2 * 0.5
            y = top + 1 + (i % 2) * 0.4
            hot = blend((200, 40, 10), (255, 220, 80), pulse * (1 - i / 12))
            c.mix(x, y, hot, 0.9 if night else 0.75)
    # lava bombs on ballistic arcs
    for k in range(14):
        p = _phase(t, 120 + k, 2)
        vx = (noise(k * 3) - 0.6) * 26
        vy = 14 + noise(k * 5) * 10
        x = cx + vx * p
        y = cy - vy * p + 26 * p * p
        if y > SHORE:
            continue
        col = blend((255, 236, 120), (200, 50, 20), p)
        c.px(x, y, col)
        c.mix(x + 1, y, col, 0.6)
        c.mix(x - vx * 0.04, y + 1, col, 0.5 if night else 0.3)


def eruption_front(c, lk, t, frame, wl):
    flake = (120, 112, 108) if not lk.night else (255, 130, 50)
    for k in range(40):
        near = noise(k * 29 + 1)
        y = loop_scroll(t, 68, 1, noise(k * 29 + 2) * 68) - 2
        x = noise(k * 29 + 3) * 64 - y * 0.3 + math.sin(loop_phase(t, 2, near)) * 0.8
        c.mix(x % 64, y, flake, (0.35 + near * 0.4) if not lk.night else (0.25 + near * 0.6))


# ------------------------------------------------------------- ghost ferry ----
_ECTO_DAY = (196, 236, 222)
_ECTO_NIGHT = (110, 255, 180)


def ghost_vessel(L, lk, t, frame):
    ecto = _ECTO_NIGHT if lk.night else _ECTO_DAY
    for (x, y), col in list(L.pix.items()):
        g = (col[0] * 0.3 + col[1] * 0.59 + col[2] * 0.11) / 255
        if noise(x * 13 + y * 7 + frame // 4) < 0.025:
            del L.pix[(x, y)]          # bits of the boat flicker out of existence
            continue
        L.pix[(x, y)] = blend((0, 30, 24) if lk.night else (90, 110, 104), ecto, 0.35 + g * 0.65)
    flicker = 0.5 + 0.5 * math.sin(loop_phase(t, 3))
    return (0.7 if not lk.night else 0.75) + flicker * 0.15


_GHOST = ["..##..", ".####.", "#o##o#", "######", "######", "#.##.#"]


def ghost_front(c, lk, t, frame, wl):
    body = (240, 244, 246) if not lk.night else (170, 255, 210)
    eye = (20, 24, 30) if not lk.night else (0, 40, 20)
    for k in range(4):
        ang = loop_phase(t, 1, k / 4)
        gx = 32 + math.cos(ang) * (22 - k * 2) - 3
        gy = 14 + math.sin(ang * 2) * 6 + k * 3
        a = 0.65 if not lk.night else 0.8
        wave = frame // 4 % 2
        for j, row in enumerate(_GHOST):
            for i, ch in enumerate(row):
                if ch == "." or (j == len(_GHOST) - 1 and (i + wave) % 2):
                    continue
                c.mix(gx + i, gy + j, eye if ch == "o" else body, a)
        if lk.night:     # glow halo
            for i in range(-1, 7):
                c.mix(gx + i, gy - 1, body, 0.15)


# -------------------------------------------------------------- frog rain ----
def frog_front(c, lk, t, frame, wl):
    night = lk.night
    green = (72, 176, 62) if not night else (34, 96, 44)
    dark = (36, 112, 40) if not night else (18, 56, 26)
    eye = (226, 244, 120) if not night else (250, 236, 90)
    for k in range(24):
        near = noise(k * 23 + 1)
        cyc = 1 + (1 if near > 0.6 else 0)
        y = loop_scroll(t, 72, cyc, noise(k * 23 + 2) * 72) - 5
        x = noise(k * 23 + 3) * 62 + math.sin(loop_phase(t, 2, near)) * 1.2
        up = (frame // 3 + k) % 4 < 2           # tumbling
        if up:
            c.hline(x, x + 2, y, green)
            c.px(x, y - 1, eye)
            c.px(x + 2, y - 1, eye)
            c.px(x - 1, y + 1, dark)
            c.px(x + 3, y + 1, dark)
        else:
            c.hline(x, x + 2, y, dark)
            c.px(x, y + 1, green)
            c.px(x + 2, y + 1, green)
            c.px(x + 1, y - 1, eye)
        if y > WATER_TOP + 8 and noise(k * 7 + frame) > 0.8:
            c.mix(x + 1, y + 2, (220, 235, 240) if not night else (120, 130, 140), 0.6)
    # frogs that already landed sit on the roofs; the one on the stack croaks
    for fx, fy in ((20, wl - 20), (44, wl - 20), (25, wl - 17), (38, wl - 17)):
        c.hline(fx, fx + 2, fy, green)
        c.px(fx, fy - 1, eye)
        c.px(fx + 2, fy - 1, eye)
    sx, sy = 31, wl - 24
    c.rect(sx, sy, sx + 3, sy + 1, green)
    c.px(sx, sy - 1, eye)
    c.px(sx + 3, sy - 1, eye)
    if night:
        c.px(sx, sy - 1, (255, 255, 160))
    puff = 0.5 + 0.5 * math.sin(loop_phase(t, 4))
    c.disc(sx + 1.5, sy + 2, 0.6 + puff * 1.3, (230, 214, 150) if not night else (160, 150, 100))


# ------------------------------------------------------------- dispatch ----
HOOKS = {
    "meteors": {"backdrop": meteors_backdrop, "front": meteors_front},
    "lake-of-fire": {"water": fire_water, "front": fire_front},
    "ufo-attack": {"front": ufo_front},
    "kraken": {"front": kraken_front},
    "rubber-duck": {"water": duck_water},
    "rainier-eruption": {"backdrop": eruption_backdrop, "front": eruption_front},
    "ghost-ferry": {"vessel": ghost_vessel, "front": ghost_front},
    "frog-rain": {"front": frog_front},
}


def hook(lk, stage):
    """The special or holiday effect for one draw stage, or None."""
    if lk.cond.holiday:
        return holidays.HOOKS.get(lk.cond.holiday, {}).get(stage)
    return HOOKS.get(lk.cond.special, {}).get(stage)
