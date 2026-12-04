"""Seattle ferry on Elliott Bay, one variant per weather condition and time of day.

The vessel is a Washington State Ferries Olympic-class boat in side elevation:
double-ended, white with WSF green trim, vehicle-deck openings along the hull,
a ribbon of passenger-cabin windows, a wheelhouse at each end and the green-
capped stack amidships. The house ferry is electric, so nothing streams off the
stack. Proportions follow the real boat (about 4:1 length to height above the
waterline) rather than a toy.

Scenes register as `seattle-ferry-<condition>-<day|night>` (see
scenes/weather.py for the conditions). `weather_set.py` renders the whole set
into assets/animations/seattle-ferry/ together with the manifest displayd reads.
"""

from __future__ import annotations

import math

from animation import Scene
from canvas import blend, loop_phase, loop_scroll, noise
from scenes import register
from scenes.sound import (draw_city, draw_sky, draw_water,
                          draw_weather, flash_level, wave_value)
from scenes import specials
from scenes.weather import ALL_CONDITIONS, Look, look, scale

# ---------------------------------------------------------------- palette ----
WHITE = (238, 240, 242)
WHITE_SHADE = (196, 202, 210)
WHITE_DEEP = (150, 158, 170)
GREEN = (18, 110, 74)          # WSF trim green
GREEN_DARK = (12, 66, 48)
BOOT = (34, 46, 44)
GLASS_DAY = (58, 76, 94)
GLASS_HI = (132, 156, 176)
DECK_GREY = (170, 176, 184)
RAIL = (208, 212, 218)
INTERIOR = (40, 42, 46)
WARM = (255, 210, 136)
WARM_DIM = (214, 160, 96)
DECK_LAMP = (232, 196, 132)
SNOW = (244, 247, 252)
FOAM = (236, 244, 248)
CARS = [(150, 40, 40), (60, 80, 130), (190, 190, 196), (40, 40, 44), (120, 124, 130)]

X0, X1 = 6, 57      # stern .. bow (the boat heads right)
WATERLINE = 54


class Layer:
    """Sparse pixel layer, so the vessel can be reflected and fogged on its own."""

    def __init__(self):
        self.pix = {}

    def px(self, x, y, col):
        self.pix[(int(x), int(y))] = col

    def hline(self, x0, x1, y, col):
        for x in range(int(x0), int(x1) + 1):
            self.px(x, y, col)


def draw_vessel(lk: Look, t, frame) -> tuple[Layer, int]:
    cond = lk.cond
    night = lk.night
    snow = cond.precip == "snow"
    flash = flash_level(lk, frame)
    roll = 0.45 + cond.wind * 0.75
    wl = WATERLINE + int(round(math.sin(loop_phase(t, 1)) * roll))
    L = Layer()

    def lit(col, shade=1.0):
        c = scale(lk.lit(col), shade)
        if flash:
            c = blend(c, (230, 234, 255), flash * 0.45)
        return c

    def top_surface(col):
        return lit(SNOW) if snow else lit(col)

    # ---- hull: boot top, white sides, green sheer stripe, car-deck openings
    ends = {wl: (10, 53), wl - 1: (9, 54), wl - 2: (8, 55), wl - 3: (7, 56)}
    for y in range(wl - 7, wl + 1):
        x0, x1 = ends.get(y, (X0, X1))
        for x in range(x0, x1 + 1):
            if y == wl:
                col = lit(BOOT, 0.8)
            elif y == wl - 1:
                col = lit(GREEN_DARK)
            elif y == wl - 2:
                col = lit(WHITE_SHADE, 0.92)        # hull turning under, out of the light
            elif y == wl - 3:
                col = lit(WHITE_SHADE)
            elif y == wl - 4:
                col = lit(GREEN)
            elif y == wl - 7:
                col = top_surface(RAIL)
            else:
                col = lit(WHITE)
                # vehicle-deck openings: 3 wide, 2 high, between frames; the
                # lower row shows the cars parked inside
                if 9 <= x <= 54 and (x - 9) % 5 < 3:
                    upper = y == wl - 6
                    if night:
                        col = blend(DECK_LAMP, INTERIOR, 0.3 if upper else 0.55)
                    else:
                        col = blend(lit(WHITE_SHADE), lit(INTERIOR), 0.62 if upper else 0.78)
                    if not upper:
                        r = noise(x * 19 + 5)
                        if r > 0.62:
                            car = CARS[int(r * 97) % len(CARS)]
                            col = blend(col, lit(car) if not night else scale(car, 0.55), 0.55)
            L.px(x, y, col)
    # the ends are open car-deck portals: a darker step at the bow and stern
    for y in (wl - 6, wl - 5):
        for x in (X0, X1):
            L.px(x, y, blend(DECK_LAMP, INTERIOR, 0.4) if night else lit(INTERIOR))

    # ---- main passenger cabin, overhanging upper deck above it
    cab0, cab1 = 10, 53
    for y in range(wl - 12, wl - 7):
        for x in range(cab0, cab1 + 1):
            if y == wl - 8:
                col = lit(WHITE_SHADE)
            elif y in (wl - 10, wl - 9):
                mullion = (x - cab0) % 4 == 3
                if mullion:
                    col = lit(WHITE_SHADE)
                elif night:
                    r = noise(x * 7 + 3)
                    col = WARM if r > 0.25 else WARM_DIM
                    if y == wl - 9:
                        col = blend(col, INTERIOR, 0.35)
                else:
                    col = lit(GLASS_HI) if y == wl - 10 else lit(GLASS_DAY)
            elif y == wl - 11:
                col = lit(WHITE, 0.84)              # shadow under the overhang
            else:
                col = lit(WHITE)
            if x in (cab0, cab1) and y != wl - 8:
                col = lit(WHITE_SHADE, 0.95)        # rounded cabin ends turn away
            L.px(x, y, col)
    L.hline(cab0 - 1, cab1 + 1, wl - 12, top_surface(DECK_GREY))

    # ---- sun-deck railing: open posts, sky shows between them
    for x in range(cab0, cab1 + 1):
        if x % 2 == 0 or x in (cab0, cab1):
            L.px(x, wl - 13, lit(RAIL, 0.95))

    # ---- upper cabin
    up0, up1 = 17, 46
    for y in range(wl - 15, wl - 12):
        for x in range(up0, up1 + 1):
            col = lit(WHITE)
            if y == wl - 14 and up0 + 1 < x < up1 - 1 and (x - up0) % 3 != 0:
                col = (blend(WARM, INTERIOR, 0.2) if noise(x * 13) > 0.3 else WARM_DIM) if night \
                    else lit(GLASS_DAY)
            if y == wl - 13:
                col = lit(WHITE_SHADE)
            L.px(x, y, col)
    L.hline(up0, up1, wl - 16, top_surface(DECK_GREY))

    # ---- wheelhouses at both ends, panoramic windows, roofs with a lip
    for wx0, wx1 in ((16, 22), (41, 47)):
        for y in range(wl - 18, wl - 15):
            for x in range(wx0, wx1 + 1):
                if y == wl - 17:
                    col = (blend(WARM_DIM, INTERIOR, 0.55) if night else lit(GLASS_DAY, 0.85))
                    if not night and x == wx1:
                        col = lit(GLASS_HI)
                else:
                    col = lit(WHITE) if y == wl - 18 else lit(WHITE_SHADE)
                L.px(x, y, col)
        L.hline(wx0 - 1, wx1 + 1, wl - 19, top_surface(DECK_GREY))

    # ---- stack amidships: white casing, WSF green cap, dark rim
    for y in range(wl - 22, wl - 15):
        for x in range(29, 35):
            if y == wl - 22:
                col = lit(BOOT)
            elif y in (wl - 21, wl - 20):
                col = lit(GREEN)
            else:
                col = lit(WHITE if x > 29 else WHITE_SHADE)
            L.px(x, y, col)
    if snow:
        L.hline(29, 34, wl - 23, lit(SNOW))

    # ---- masts with yards on each wheelhouse
    for mx in (19, 44):
        for y in range(wl - 24, wl - 19):
            L.px(mx, y, lit(RAIL, 0.9))
        L.hline(mx - 1, mx + 1, wl - 22, lit(RAIL, 0.85))

    # ---- navigation lights at night: white masthead lights, green starboard
    if night:
        L.px(44, wl - 25, (255, 255, 240))
        L.px(19, wl - 25, (236, 236, 224))
        L.px(48, wl - 17, (60, 255, 140))
        # deck floodlight spill on the rail
        for x in range(cab0, cab1 + 1, 6):
            L.px(x, wl - 7, blend(DECK_LAMP, lit(RAIL), 0.4))
    return L, wl


def composite(c, L: Layer, lk: Look, alpha: float = 1.0):
    fog = lk.cond.fog * (0.45 if not lk.night else 0.32) + max(0.0, lk.cond.haze - 0.5) * 0.25
    for (x, y), col in L.pix.items():
        if fog:
            col = blend(col, lk.fog_col, fog)
        if alpha >= 1.0:
            c.px(x, y, col)
        else:
            c.mix(x, y, col, alpha)


def reflect(c, L: Layer, lk: Look, t, wl):
    """The hull mirrored into the water below it, broken up by the swell."""
    calm = 1 - lk.cond.wind * 0.6
    for y in range(wl + 1, min(c.height, wl + 11)):
        k = y - wl
        src_y = wl - k
        wob = int(round(math.sin(loop_phase(t, 2, k * 0.17) + k * 0.9) * (0.5 + lk.cond.wind)))
        for x in range(c.width):
            col = L.pix.get((x + wob, src_y))
            if col is None:
                continue
            if noise(x * 7 + y * 13) < 0.15 * (1 + lk.cond.wind):
                continue
            c.mix(x, y, col, max(0.0, (0.42 - k * 0.035) * calm))


def draw_wash(c, lk: Look, t, frame, wl):
    """Bow wave, foam along the waterline, stern churn, diverging wake."""
    wind = lk.cond.wind
    foam = lk.lit(FOAM) if not lk.night else blend(lk.lit(FOAM), (150, 160, 170), 0.35)
    crest = blend(foam, lk.water_near, 0.45)

    # waterline: water laps over the boot top
    for x in range(10, 54):
        v = wave_value(x, wl + 2, t, wind)
        if v > 0.2:
            c.px(x, wl, blend(c.get(x, wl + 1) or crest, crest, 0.3))
        r = noise(x * 3 + frame * 7)
        if r > 0.72:
            c.mix(x, wl + 1, foam, 0.6)

    # bow wave: a pressure ridge pushed ahead and out from the stem
    swellk = 0.5 + 0.5 * math.sin(loop_phase(t, 2))
    for i in range(8):
        x = 52 + i
        h = int(round((math.sin((i + 1) / 9 * math.pi) * (1.6 + wind * 1.4 + swellk * 0.6))))
        for dy in range(h):
            if noise(x * 5 + dy * 3 + frame) > 0.18:
                c.mix(x, wl - dy, foam if dy < h - 1 else crest, 0.85 - dy * 0.15)
        c.mix(x, wl + 1, crest, 0.6)

    # diverging wave from the bow, running back toward the viewer
    for i in range(22):
        x = 55 - i * 1.05
        y = wl + 2 + i * 0.42
        if y >= c.height:
            break
        if noise(int(x) * 11 + int(y) * 5 + frame // 2) > 0.3:
            c.mix(x, y, crest, 0.55 - i * 0.018)
            if i % 3 == 0:
                c.mix(x + 1, y, foam, 0.35)

    # stern churn and the wake trailing astern, scrolling away to the left
    for k in range(26):
        span = 14
        x = 10 - loop_scroll(t, span, 2, noise(k * 9 + 1) * span)
        y = wl - 1 + int(noise(k * 9 + 2) * 4)
        ln = 1 + int(noise(k * 9 + 3) * 3)
        a = 0.85 * (x + 4) / 14
        for dx in range(ln):
            c.mix(x - dx, y, foam if noise(k * 9 + 4) > 0.35 else crest, max(0.0, a))
    for x in range(0, 10):
        c.mix(x, wl, crest, 0.5)


class FerryScene(Scene):
    native_size = (64, 64)
    default_frames = 40
    default_delay_ms = 100
    condition = None
    night = False

    def render(self, c, t, frame):
        lk = look(self.condition, self.night)
        hook = lambda stage: specials.hook(lk, stage)  # noqa: E731
        draw_sky(c, lk, t, frame)
        draw_city(c, lk, t, frame)
        if f := hook("backdrop"):
            f(c, lk, t, frame)
        draw_water(c, lk, t, frame)
        if f := hook("water"):
            f(c, lk, t, frame)
        L, wl = draw_vessel(lk, t, frame)
        alpha = 1.0
        if f := hook("vessel"):
            alpha = f(L, lk, t, frame)
        reflect(c, L, lk, t, wl)
        composite(c, L, lk, alpha)
        draw_wash(c, lk, t, frame, wl)
        draw_weather(c, lk, t, frame)
        if f := hook("front"):
            f(c, lk, t, frame, wl)


def variant_name(condition: str, night: bool) -> str:
    return f"seattle-ferry-{condition}-{'night' if night else 'day'}"


for _cond in ALL_CONDITIONS:
    for _night in (False, True):
        register(type(
            "Ferry_" + _cond.name.replace("-", "_") + ("_night" if _night else "_day"),
            (FerryScene,),
            {
                "name": variant_name(_cond.name, _night),
                "description": f"WSF ferry on Elliott Bay, {_cond.label.lower()}, "
                               f"{'night' if _night else 'day'}",
                "condition": _cond,
                "night": _night,
            },
        ))
