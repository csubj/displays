"""Holiday ferry conditions: the idle image for a whole day and night.

displayd shows a holiday instead of the weather on every local day its
`dates` match (see scenes/weather.py and the manifest), so these are dressed
versions of the ordinary crossing rather than one-off events. They use the
same four hooks as scenes/specials.py:

    backdrop(c, lk, t, frame)        after the sky and skyline, before the water
    water(c, lk, t, frame)           after the water, before the vessel
    vessel(L, lk, t, frame) -> alpha add to the vessel layer (it rolls with the
                                     boat and is mirrored into the water)
    front(c, lk, t, frame, wl)       last, over everything

Every holiday has a day and a night look (check `lk.night`); emissive things
(bulbs, lanterns, fireworks) are drawn unlit at night so they glow. Every
moving part is driven by `t` through loop-safe helpers, so the 40-frame loop
has no seam.
"""

from __future__ import annotations

import math

from canvas import blend, loop_phase, loop_scroll, noise
from scenes.sound import SHORE, WATER_TOP
from scenes.weather import scale

TAU = 2 * math.pi

RED = (214, 34, 40)
WHITE = (240, 240, 236)
BLUE = (36, 62, 170)
GOLD = (255, 200, 60)
GREEN = (30, 168, 72)
RAINBOW = [(228, 3, 3), (255, 140, 0), (255, 237, 0), (0, 128, 38), (36, 64, 142), (115, 41, 130)]


def _phase(t, k, cycles=1):
    """0..1 position of particle `k` that wraps exactly at the loop seam."""
    return (t * cycles + noise(k * 7 + 3)) % 1.0


def _chase(t, n, cycles=2):
    """Step of an n-colour light chase; whole cycles per loop, so no seam."""
    return int(t * n * cycles) % n


def _wl(L):
    """The waterline row of the vessel layer (its lowest row, the boot top)."""
    return max(y for _, y in L.pix)


def _paint(lk, col, glow):
    """A colour on the boat: lit by the scene, or self-lit (bulbs) at night."""
    if glow and lk.night:
        return col
    return lk.lit(col)


# ------------------------------------------------------------ dress ship ----
def _dress_points(wl):
    """Signal-flag line run bow -> foremast -> mainmast -> stern ("dressed overall")."""
    legs = [((57, wl - 7), (44, wl - 24)), ((44, wl - 24), (19, wl - 24)), ((19, wl - 24), (6, wl - 7))]
    pts = []
    for (x0, y0), (x1, y1) in legs:
        n = int(max(abs(x1 - x0), abs(y1 - y0)))
        for i in range(n):
            s = i / n
            sag = math.sin(s * math.pi) * (2 if y0 == y1 else 1.2)
            pts.append((round(x0 + (x1 - x0) * s), round(y0 + (y1 - y0) * s + sag)))
    out, seen = [], set()
    for p in pts:
        if p not in seen:
            seen.add(p)
            out.append(p)
    return out


def dress_ship(L, lk, t, frame, colors, bulbs=False):
    """Flags (or, at night with bulbs, coloured lights) strung over the masts."""
    wl = _wl(L)
    pts = _dress_points(wl)
    for i, (x, y) in enumerate(pts):
        if bulbs and lk.night:
            if i % 2:
                continue
            col = colors[(i // 2 + _chase(t, len(colors))) % len(colors)]
            L.px(x, y, col if (i // 2 + frame) % 5 else blend(col, (255, 255, 255), 0.5))
        else:
            col = colors[(i // 2) % len(colors)]
            L.px(x, y, _paint(lk, col, False))
            flutter = math.sin(loop_phase(t, 3, i * 0.15)) > 0.2
            if i % 2 == 0 and flutter:
                L.px(x, y + 1, _paint(lk, col, False))


def string_lights(L, lk, t, frame, colors, rows=None, glow_day=0.75):
    """Bulbs along the sheer, the cabin roof and the sun deck, chasing."""
    wl = _wl(L)
    rows = rows or [(6, 57, wl - 7), (9, 54, wl - 12), (17, 46, wl - 16)]
    n = 0
    for x0, x1, y in rows:
        for x in range(x0, x1 + 1, 2):
            col = colors[(n + _chase(t, len(colors))) % len(colors)]
            if lk.night:
                twinkle = noise(x * 17 + y * 5 + frame // 2) > 0.12
                L.px(x, y, col if twinkle else scale(col, 0.55))
            else:
                L.px(x, y, blend(lk.lit(col), (255, 255, 255), 0.15 * glow_day))
            n += 1


def flag(L, lk, t, mast_x, top, rows):
    """A flag flying astern (to the left) of a mast that is extended to `top`.

    `rows` is a list of strings, hoist (mast side) on the right; each char is a
    key into the colour map below."""
    cmap = {"r": RED, "w": WHITE, "b": BLUE, "*": WHITE}
    wl = _wl(L)
    for y in range(top, wl - 23):
        L.px(mast_x, y, _paint(lk, (208, 212, 218), False))
    w = len(rows[0])
    for j, row in enumerate(rows):
        for i, ch in enumerate(reversed(row)):
            x = mast_x - 1 - i
            wave = round(math.sin(loop_phase(t, 2, -i * 0.12)) * (i / w) * 1.2)
            col = RAINBOW[int(ch)] if ch.isdigit() else cmap.get(ch)
            if col is None:
                continue
            L.px(x, top + j + wave, _paint(lk, col, False))


# ------------------------------------------------------------- fireworks ----
def _bursts(t, n, colors, xs, ys, seed, cycles=2, size=(7, 13)):
    """Particles of `n` shells: rockets climbing, then rings that fall and fade.

    Returns (x, y, colour, alpha) for the sky; `fireworks_water` mirrors them."""
    out = []
    for k in range(n):
        p = (t * cycles + k / n + noise(seed + k) * 0.08) % 1.0
        bx = xs[0] + noise(seed + k * 7) * (xs[1] - xs[0])
        by = ys[0] + noise(seed + k * 11) * (ys[1] - ys[0])
        col = colors[int(noise(seed + k * 13) * 97) % len(colors)]
        if p < 0.2:
            q = p / 0.2
            y = SHORE - (SHORE - by) * q
            out.append((bx, y, (255, 230, 180), 0.9))
            out.append((bx, y + 1, (255, 150, 70), 0.45))
            continue
        a = (p - 0.2) / 0.8
        R = size[0] + noise(seed + k * 17) * (size[1] - size[0])
        r = R * (1 - (1 - a) ** 2)
        fade = (1 - a) ** 1.4
        m = 18
        spin = noise(seed + k * 3) * math.pi
        for i in range(m):
            ang = i / m * TAU + spin
            x = bx + math.cos(ang) * r
            y = by + math.sin(ang) * r * 0.9 + a * a * 4
            out.append((x, y, blend((255, 255, 236), col, min(1.0, a * 3)), min(1.0, fade * 1.3)))
            if a > 0.45 and noise(seed + k * 5 + i * 3 + int(a * 20)) > 0.6:     # crackle
                out.append((x + 1, y + 1, (255, 255, 220), fade))
            if a > 0.08:
                out.append((bx + math.cos(ang) * r * 0.72, by + math.sin(ang) * r * 0.65 + a * a * 3,
                            col, fade * 0.45))
        if a < 0.15:
            out.append((bx, by, (255, 255, 255), 1.0))
            out.append(("glow", bx, by, col, R))
    return out


def fireworks_sky(c, lk, parts):
    for p in parts:
        if p[0] == "glow":
            _, bx, by, col, R = p
            for dy in range(-int(R), int(R) + 1):
                for dx in range(-int(R), int(R) + 1):
                    d = math.hypot(dx, dy)
                    if d < R and by + dy < WATER_TOP:
                        c.mix(bx + dx, by + dy, col, 0.16 * (1 - d / R) * (1 if lk.night else 0.4))
            continue
        x, y, col, a = p
        if y < WATER_TOP:
            c.mix(x, y, col, a * (1 if lk.night else 0.75))


def fireworks_water(c, lk, t, parts):
    for p in parts:
        if p[0] == "glow":
            continue
        x, y, col, a = p
        if y >= SHORE:
            continue
        ry = WATER_TOP + (SHORE - y) * 0.7
        wob = math.sin(loop_phase(t, 2, ry * 0.1) + ry) * 0.9
        if ry < c.height and noise(int(x) * 13 + int(ry) * 7) > 0.25:
            c.mix(x + wob, ry, col, a * (0.45 if lk.night else 0.2))


def _needle_lit(c, lk, cols, t):
    """Light the Space Needle's halo in colours (it is at x=9, halo row 18)."""
    for i, px in enumerate(range(5, 14)):
        col = cols[(i + _chase(t, len(cols))) % len(cols)]
        c.mix(px, 18, col, 0.8)
        if 6 <= px <= 12:
            c.mix(px, 19, col, 0.45)
        if 7 <= px <= 11:
            c.mix(px, 17, col, 0.4)


# -------------------------------------------------------------- confetti ----
def confetti(c, t, frame, colors, n=46, alpha=0.9):
    for k in range(n):
        near = noise(k * 23 + 1)
        cyc = 1 + (1 if near > 0.55 else 0)
        y = loop_scroll(t, 70, cyc, noise(k * 23 + 2) * 70) - 4
        x = noise(k * 23 + 3) * 64 + math.sin(loop_phase(t, 2, near)) * 2
        col = colors[k % len(colors)]
        c.mix(x, y, col, alpha)
        if (frame // 2 + k) % 4 == 0:
            c.mix(x + 1, y, col, alpha * 0.8)


# ---------------------------------------------------------------- hearts ----
_HEART_BIG = [".#.#.", "#####", "#####", ".###.", "..#.."]
_HEART_SMALL = ["#.#", "###", ".#."]


def _sprite(c, x, y, rows, col, a=1.0, cmap=None):
    for j, row in enumerate(rows):
        for i, ch in enumerate(row):
            if ch == ".":
                continue
            c.mix(x + i, y + j, (cmap or {}).get(ch, col), a)


# ------------------------------------------------------------- new year ----
_NY_COLORS = [(255, 214, 90), (255, 255, 240), (255, 90, 120), (120, 200, 255), (190, 120, 255)]


def _ny_parts(t):
    # the Space Needle show plus shells over the bay
    return (_bursts(t, 3, [(255, 214, 90), (255, 255, 240)], (5, 14), (4, 9), seed=301, size=(6, 11))
            + _bursts(t, 4, _NY_COLORS, (18, 60), (4, 16), seed=331))


def newyear_backdrop(c, lk, t, frame):
    if lk.night:
        fireworks_sky(c, lk, _ny_parts(t))
        _needle_lit(c, lk, [(255, 214, 90), (255, 255, 240)], t)


def newyear_water(c, lk, t, frame):
    if lk.night:
        fireworks_water(c, lk, t, _ny_parts(t))


def newyear_vessel(L, lk, t, frame):
    dress_ship(L, lk, t, frame, [GOLD, WHITE, (190, 120, 255), (120, 200, 255)], bulbs=True)
    return 1.0


def newyear_front(c, lk, t, frame, wl):
    if not lk.night:
        confetti(c, t, frame, [GOLD, (255, 90, 120), (120, 200, 255), (120, 230, 140), WHITE])
        # a few balloons rising off the deck
        for k in range(4):
            y = wl - 4 - loop_scroll(t, 60, 1, noise(k * 41) * 60)
            x = 12 + k * 12 + math.sin(loop_phase(t, 2, k * 0.3)) * 1.5
            col = [(255, 90, 120), GOLD, (120, 200, 255), (190, 120, 255)][k]
            c.disc(x, y, 1.5, col)
            c.px(x - 0.5, y - 1, blend(col, WHITE, 0.6))
            c.mix(x, y + 2, (200, 200, 200), 0.6)
    else:
        confetti(c, t, frame, [GOLD, WHITE], n=18, alpha=0.55)


# ------------------------------------------------------- lunar new year ----
_LANTERN_X = (12, 20, 26, 37, 43, 51)


def _lanterns(L, lk, t, frame):
    wl = _wl(L)
    night = lk.night
    for i, x in enumerate(_LANTERN_X):
        y = wl - 11
        sway = 1 if math.sin(loop_phase(t, 1, i * 0.17)) > 0.6 else 0
        body = (255, 60, 36) if night else lk.lit((206, 28, 28))
        core = (255, 190, 90) if night else lk.lit((236, 52, 40))
        cap = (255, 210, 90) if night else lk.lit(GOLD)
        L.px(x + sway, y, cap)
        for dx in (0, 1):
            L.px(x + dx + sway, y + 1, body)
            L.px(x + dx + sway, y + 2, core if dx == 0 else body)
        L.px(x + sway, y + 3, cap)
        if (frame + i) % 8 < 4:
            L.px(x + 1 + sway, y + 3, cap)          # tassel


def _lny_parts(t):
    return _bursts(t, 4, [(255, 60, 40), (255, 200, 60), (255, 120, 40)], (6, 60), (5, 17),
                   seed=401, size=(4, 8))


def lny_backdrop(c, lk, t, frame):
    if lk.night:
        fireworks_sky(c, lk, _lny_parts(t))
        _needle_lit(c, lk, [(255, 50, 40), (255, 200, 60)], t)


def lny_water(c, lk, t, frame):
    if lk.night:
        fireworks_water(c, lk, t, _lny_parts(t))


def lny_vessel(L, lk, t, frame):
    dress_ship(L, lk, t, frame, [(214, 30, 30), GOLD], bulbs=True)
    _lanterns(L, lk, t, frame)
    return 1.0


def lny_front(c, lk, t, frame, wl):
    # firecracker sparks crackling on the bow and stern
    for k in range(10):
        p = _phase(t, 410 + k, 3)
        if p > 0.4:
            continue
        x = (4 if k % 2 else 58) + (noise(k * 5) - 0.5) * 6
        y = wl - 9 - noise(k * 9) * 6
        col = (255, 230, 120) if k % 3 else (255, 80, 40)
        c.mix(x, y, col, (1 - p / 0.4) * (1 if lk.night else 0.8))
        c.mix(x + 1, y - 1, col, (1 - p / 0.4) * 0.5)


# --------------------------------------------------------------- valentine ----
def valentine_backdrop(c, lk, t, frame):
    if lk.night:
        # a heart-shaped moon with a soft pink halo
        mx, my = 47, 5
        for dy in range(-6, 10):
            for dx in range(-6, 12):
                d = math.hypot(dx - 2, dy - 2)
                if d < 8:
                    c.mix(mx + dx, my + dy, (200, 90, 150), 0.25 * (1 - d / 8) ** 2)
        _sprite(c, mx, my, _HEART_BIG, (255, 170, 200))
        c.px(mx + 1, my + 1, (255, 230, 240))


def valentine_front(c, lk, t, frame, wl):
    night = lk.night
    cols = [(236, 40, 90), (255, 110, 160), (255, 190, 210)] if not night else \
        [(255, 70, 130), (255, 130, 190), (220, 90, 255)]
    for k in range(12):
        big = k % 4 == 0
        y = wl - 16 - loop_scroll(t, 50, 1, noise(k * 31 + 1) * 50)
        x = 28 + (noise(k * 31 + 2) - 0.5) * 50 + math.sin(loop_phase(t, 2, noise(k))) * 2
        if y < -6:
            continue
        a = 0.95 if y > 4 else 0.6
        _sprite(c, x, y, _HEART_BIG if big else _HEART_SMALL, cols[k % len(cols)], a)


def valentine_vessel(L, lk, t, frame):
    string_lights(L, lk, t, frame, [(255, 70, 130), (255, 190, 210), (220, 90, 255)],
                  rows=[(9, 54, _wl(L) - 12)])
    return 1.0


# ------------------------------------------------------------ St Patrick ----
def _rainbow(c, lk, cx, cy, r_out, alpha):
    width = len(RAINBOW)
    for y in range(0, SHORE + 1):
        for x in range(c.width):
            d = math.hypot(x - cx, (y - cy) * 1.05)
            band = int(r_out - d)
            if 0 <= band < width:
                a = alpha * (0.6 if y > 24 else 1.0)
                c.mix(x, y, RAINBOW[band], a)


_SHAMROCK = [".#.", "###", ".#."]


def stpat_backdrop(c, lk, t, frame):
    if not lk.night:
        _rainbow(c, lk, 30, 40, 36, 0.42)
        # the pot of gold where it meets the shore
        c.hline(58, 61, SHORE - 1, (30, 30, 30))
        c.hline(59, 60, SHORE, (30, 30, 30))
        c.hline(58, 61, SHORE - 2, GOLD)
        if frame % 8 < 4:
            c.px(59, SHORE - 3, (255, 250, 200))
    else:
        _needle_lit(c, lk, [(40, 220, 90), (150, 255, 160)], t)


def stpat_water(c, lk, t, frame):
    # the bay is dyed green
    dye = (24, 150, 70) if not lk.night else (10, 90, 40)
    for y in range(WATER_TOP, c.height):
        for x in range(c.width):
            c.mix(x, y, dye, 0.5 if not lk.night else 0.55)
    for k in range(7):
        x = 64 - loop_scroll(t, 72, 1, noise(k * 19) * 72) - 4
        y = WATER_TOP + 3 + noise(k * 23) * 26 + math.sin(loop_phase(t, 2, k * 0.2)) * 0.6
        col = (180, 255, 150) if not lk.night else (110, 230, 120)
        _sprite(c, x, y, _SHAMROCK, col, 0.95)
        c.mix(x + 1, y + 3, scale(col, 0.6), 0.8)


def stpat_vessel(L, lk, t, frame):
    dress_ship(L, lk, t, frame, [GREEN, WHITE, (255, 136, 30)], bulbs=True)
    return 1.0


# ------------------------------------------------------------------ Pride ----
_PRIDE_FLAG = ["000000", "111111", "222222", "333333", "444444", "555555"]


def pride_backdrop(c, lk, t, frame):
    if not lk.night:
        _rainbow(c, lk, 30, 40, 36, 0.38)
        return
    _needle_lit(c, lk, RAINBOW, t)
    # searchlights sweeping up from the waterfront in rainbow colours
    for i, x0 in enumerate((16, 28, 40, 52)):
        ang = -math.pi / 2 + math.sin(loop_phase(t, 1, i * 0.25)) * 0.45
        col = RAINBOW[(i * 2 + 1) % len(RAINBOW)]
        for s in range(2, 34):
            x = x0 + math.cos(ang) * s
            y = SHORE - 2 + math.sin(ang) * s
            if y < 0:
                break
            c.mix(x, y, col, 0.6 * (1 - s / 40))
            c.mix(x + 1, y, col, 0.35 * (1 - s / 40))
            c.mix(x - 1, y, col, 0.15 * (1 - s / 40))


def pride_vessel(L, lk, t, frame):
    dress_ship(L, lk, t, frame, RAINBOW, bulbs=True)
    flag(L, lk, t, 19, _wl(L) - 31, _PRIDE_FLAG)
    return 1.0


# ------------------------------------------------------- Fourth of July ----
_US_FLAG = ["rrrrbbb", "wwwwb*b", "rrrrbbb", "wwwwwww", "rrrrrrr"]


def _july_parts(t):
    return (_bursts(t, 5, [RED, WHITE, (90, 130, 255)], (8, 60), (3, 16), seed=701, size=(6, 12))
            + _bursts(t, 2, [GOLD, WHITE], (20, 44), (8, 14), seed=761, size=(3, 6), cycles=3))


def july_backdrop(c, lk, t, frame):
    if lk.night:
        fireworks_sky(c, lk, _july_parts(t))
        _needle_lit(c, lk, [RED, WHITE, (90, 130, 255)], t)


def july_water(c, lk, t, frame):
    if lk.night:
        fireworks_water(c, lk, t, _july_parts(t))


def july_vessel(L, lk, t, frame):
    dress_ship(L, lk, t, frame, [RED, WHITE, BLUE], bulbs=True)
    flag(L, lk, t, 19, _wl(L) - 29, _US_FLAG)
    if not lk.night:      # bunting along the sun-deck rail
        wl = _wl(L)
        for x in range(10, 54):
            sag = (x - 10) % 6
            y = wl - 12 + (1 if 1 <= sag <= 4 else 0) + (1 if 2 <= sag <= 3 else 0)
            L.px(x, y, lk.lit([RED, WHITE, BLUE][(x // 2) % 3]))
    return 1.0


# -------------------------------------------------------------- Halloween ----
_PUMPKIN = [".g..", "oooo", "eoeo", "omMo"]


def _pumpkins(L, lk, frame):
    wl = _wl(L)
    night = lk.night
    flick = 0.75 + 0.25 * noise(frame * 3 + 1)
    cmap = {
        "g": _paint(lk, (40, 110, 30), False),
        "o": lk.lit((236, 120, 20)) if not night else (150, 70, 14),
        "e": lk.lit((40, 20, 10)) if not night else scale((255, 220, 90), flick),
        "M": lk.lit((40, 20, 10)) if not night else scale((255, 190, 60), flick),
        "m": lk.lit((40, 20, 10)) if not night else scale((255, 160, 40), flick),
    }
    for px, top in ((12, wl - 16), (49, wl - 16), (24, wl - 20), (37, wl - 20)):
        for j, row in enumerate(_PUMPKIN):
            for i, ch in enumerate(row):
                if ch != ".":
                    L.px(px + i, top + j, cmap[ch])


def halloween_backdrop(c, lk, t, frame):
    if lk.night:
        mx, my = 47, 9
        for dy in range(-11, 12):
            for dx in range(-11, 12):
                d = math.hypot(dx, dy)
                if 5 < d < 11:
                    c.mix(mx + dx, my + dy, (255, 140, 40), 0.22 * (1 - (d - 5) / 6) ** 2)
        c.disc(mx, my, 5.2, (250, 168, 70))
        for x, y in ((mx - 2, my - 1), (mx + 1, my + 2), (mx + 2, my - 2)):
            c.disc(x, y, 0.9, (222, 132, 52))
        # a witch crossing the moon once per loop
        wx = 64 - loop_scroll(t, 84, 1, 0) + 10
        wy = my + 1 + math.sin(loop_phase(t, 2)) * 1.5
        sil = (20, 10, 28)
        c.hline(wx - 3, wx + 3, wy + 1, sil)                  # broom
        c.px(wx + 4, wy + 1, sil)
        c.px(wx + 4, wy, sil)
        c.rect(wx - 1, wy - 2, wx, wy, sil)                   # body
        c.px(wx, wy - 3, sil)                                 # hat
        c.px(wx - 1, wy - 3, sil)
        c.px(wx, wy - 4, sil)
    else:
        c.disc(50, 7, 2.4, (255, 226, 170))


def halloween_vessel(L, lk, t, frame):
    _pumpkins(L, lk, frame)
    if lk.night:
        string_lights(L, lk, t, frame, [(255, 130, 20), (160, 60, 255)], rows=[(6, 57, _wl(L) - 7)])
    return 1.0


def halloween_front(c, lk, t, frame, wl):
    sil = (16, 8, 22) if lk.night else (40, 26, 34)
    for k in range(7):
        ang = loop_phase(t, 1 + k % 2, k / 7)
        x = 32 + math.cos(ang) * (14 + noise(k) * 14)
        y = 12 + math.sin(ang * 2) * 5 + noise(k * 3) * 10
        up = (frame + k * 2) % 4 < 2
        c.px(x, y, sil)
        if up:
            c.px(x - 1, y - 1, sil)
            c.px(x + 1, y - 1, sil)
            c.px(x - 2, y - 2, sil)
            c.px(x + 2, y - 2, sil)
        else:
            c.px(x - 1, y, sil)
            c.px(x + 1, y, sil)
            c.px(x - 2, y + 1, sil)
            c.px(x + 2, y + 1, sil)


# -------------------------------------------------------------- Christmas ----
_XMAS_LIGHTS = [(255, 40, 40), (40, 220, 80), (60, 120, 255), (255, 200, 40), (255, 255, 240)]


def christmas_vessel(L, lk, t, frame):
    wl = _wl(L)
    night = lk.night
    string_lights(L, lk, t, frame, _XMAS_LIGHTS)
    # light lines from the masts down to the bow and stern, like the Argosy
    # Christmas Ships
    for i, (x, y) in enumerate(_dress_points(wl)):
        if i % 2 == 0:
            col = _XMAS_LIGHTS[(i // 2 + _chase(t, len(_XMAS_LIGHTS))) % len(_XMAS_LIGHTS)]
            L.px(x, y, col if night else blend(lk.lit(col), (255, 255, 255), 0.1))
    # a tree on the sun deck, between the after wheelhouse and the stack
    cx, base = 25, wl - 17
    green = lk.lit((26, 110, 48)) if not night else (24, 96, 44)
    L.px(cx, base, _paint(lk, (110, 70, 40), False))
    for h in range(1, 8):
        half = (8 - h) // 2
        for dx in range(-half, half + 1):
            col = green
            if night and (dx * 2 + h * 3) % 5 == 0:
                col = _XMAS_LIGHTS[(dx + h + _chase(t, len(_XMAS_LIGHTS))) % len(_XMAS_LIGHTS)]
            elif (dx * 3 + h) % 5 == 0 and not night:
                col = lk.lit((214, 40, 40))
            L.px(cx + dx, base - h, col)
    star = (255, 240, 120) if night else lk.lit(GOLD)
    L.px(cx, base - 8, star)
    if night and frame % 10 < 5:
        L.px(cx - 1, base - 8, scale(star, 0.6))
        L.px(cx + 1, base - 8, scale(star, 0.6))
    # a wreath on the bow
    wx, wy = 52, wl - 5
    for dx, dy in ((0, -1), (1, -1), (-1, 0), (2, 0), (0, 1), (1, 1)):
        L.px(wx + dx, wy + dy, lk.lit((30, 120, 50)) if not night else (30, 90, 40))
    L.px(wx, wy + 2, lk.lit((220, 30, 30)) if not night else (200, 40, 40))
    return 1.0


def christmas_front(c, lk, t, frame, wl):
    if lk.night:      # glow round the tree star
        for dy in range(-2, 3):
            for dx in range(-2, 3):
                d = math.hypot(dx, dy)
                if 0 < d < 2.5:
                    c.mix(25 + dx, wl - 25 + dy, (255, 230, 140), 0.25 * (1 - d / 2.5))


# ------------------------------------------------------------- dispatch ----
HOOKS = {
    "new-year": {"backdrop": newyear_backdrop, "water": newyear_water, "vessel": newyear_vessel,
                 "front": newyear_front},
    "lunar-new-year": {"backdrop": lny_backdrop, "water": lny_water, "vessel": lny_vessel,
                       "front": lny_front},
    "valentines": {"backdrop": valentine_backdrop, "vessel": valentine_vessel, "front": valentine_front},
    "st-patricks": {"backdrop": stpat_backdrop, "water": stpat_water, "vessel": stpat_vessel},
    "pride": {"backdrop": pride_backdrop, "vessel": pride_vessel},
    "independence-day": {"backdrop": july_backdrop, "water": july_water, "vessel": july_vessel},
    "halloween": {"backdrop": halloween_backdrop, "vessel": halloween_vessel, "front": halloween_front},
    "christmas": {"vessel": christmas_vessel, "front": christmas_front},
}
