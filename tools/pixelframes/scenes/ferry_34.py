"""Seattle ferry scene, three-quarter view: the ferry bearing down on the camera
from the port bow quarter, close enough that the bow wave and spray read in
perspective.

The ship is built from a tapered hull plus deckhouse blocks projected through an
oblique camera (`View`), so the near side, the bow face and the deck tops land
where perspective puts them. Motion is a bob, a pitch and a heel, all periodic in
`t`, so the loop has no seam.
"""

from __future__ import annotations

import math

from animation import Scene
from canvas import blend, loop_scroll, noise
from scenes import register
from scenes.puget import (CREST, FOAM, SPRAY, WATER_MID, WATER_NEAR,
                          draw_city, draw_lightning, draw_sky, draw_water,
                          draw_water_near)

# ---------------------------------------------------------------- palette ----
HULL_WHITE = (238, 243, 248)
HULL_LIT = (252, 254, 255)
HULL_SHADE = (176, 188, 206)
HULL_DARK = (96, 108, 128)
TRIM_GREEN = (10, 106, 58)
TRIM_GREEN_D = (6, 62, 38)
DECK = (104, 116, 136)
DECK_EDGE = (70, 82, 102)
CABIN_WHITE = (240, 245, 250)
CABIN_SHADE = (206, 216, 230)
ROOF = (158, 170, 190)
ROOF_EDGE = (96, 108, 128)
OUTLINE = (44, 56, 74)
WINDOW = (14, 24, 40)
WINDOW_LIT = (250, 190, 100)
FUNNEL = (32, 40, 54)
FUNNEL_LIT = (52, 62, 78)
MAST = (200, 210, 222)

# heights above the waterline, in pixels
DECK_H = 5.5
CABIN_H = 10.0
PILOT_H = 12.5
FUNNEL_H = 14.0
BOW_HALF = 0.28


class View:
    """Oblique projection of ship coordinates (s along the hull from stern 0 to
    bow 1, w across the beam, h above the waterline) onto the panel."""

    ox = 12.0
    oy = 27.0
    lx = 30.0   # the bow lies forward and to the right
    ly = 6.0    # and nearer the camera, so lower on screen
    wx = -3.0   # the near side of the hull leans down and to the left
    wy = 2.2
    hy = 1.15   # heights are exaggerated so the deckhouse reads at 64px
    # perspective: the bow is nearer the camera, so the ship grows toward it
    k0 = 0.85
    k1 = 0.4

    def __init__(self, bob=0.0, pitch=0.0, roll=0.0):
        self.bob = bob
        self.pitch = pitch
        self.roll = roll

    def p(self, s, w, h):
        k = self.k0 + self.k1 * s
        x = self.ox + s * self.lx + w * self.wx * k
        y = self.oy + s * self.ly + w * self.wy * k - h * self.hy * k
        y += self.bob + self.pitch * (s - 0.5) + self.roll * w
        return x, y

    def quad(self, a, b, c, d, color, canvas):
        canvas.polygon([self.p(s, w, h) for s, w, h in (a, b, c, d)], color)


def beam(s):
    """Half-beam at station s: full width amidships, rounded in to the bow."""
    if s <= 0.7:
        return 1.0
    t = (s - 0.7) / 0.3
    return max(BOW_HALF, 1.0 - (1.0 - BOW_HALF) * t * t)


def deck_h(s):
    """Deck height above the waterline, rising at the bow."""
    return DECK_H + 0.6 * max(0.0, (s - 0.8) / 0.2)


@register
class FerryThreeQuarterScene(Scene):
    name = "seattle-ferry-34"
    description = "WSF ferry bearing down at a 3/4 angle, storm sea at night"
    native_size = (64, 64)
    default_frames = 40
    default_delay_ms = 90

    # ---------------------------------------------------------------- hull ----
    def band(self, c, v, w_off, hi, lo, color, stations):
        """A stripe following the hull: fill between two height curves."""
        pts = [v.p(s, beam(s) - w_off, hi(s)) for s in stations]
        pts += [v.p(s, beam(s) - w_off, lo(s)) for s in reversed(stations)]
        c.polygon(pts, color)

    def draw_hull(self, c, v):
        stations = [i / 32 for i in range(33)]

        # submerged footprint, so the hull sits in the water instead of on it
        footprint = [v.p(0.0, -beam(0.0), -0.7), v.p(1.0, -BOW_HALF, -0.7),
                     v.p(1.0, BOW_HALF, -0.7), v.p(0.0, beam(0.0), -0.7)]
        c.polygon(footprint, blend(WATER_NEAR, WATER_MID, 0.6))

        # near-side topsides, bow taper included
        near = [v.p(s, beam(s), 0.0) for s in stations]
        near += [v.p(s, beam(s), deck_h(s)) for s in reversed(stations)]
        c.polygon(near, HULL_WHITE)

        # bow face, shaded so the stem reads as a separate plane
        v.quad((1.0, -BOW_HALF, 0.0), (1.0, BOW_HALF, 0.0),
               (1.0, BOW_HALF, deck_h(1.0)), (1.0, -BOW_HALF, deck_h(1.0)),
               HULL_SHADE, c)

        # boot stripe at the waterline and the WSF green sheer stripe
        self.band(c, v, 0.02, lambda s: 0.6, lambda s: 0.0,
                  blend(HULL_DARK, WATER_NEAR, 0.2), stations)
        self.band(c, v, 0.02, lambda s: deck_h(s) - 1.0, lambda s: deck_h(s) - 1.9,
                  TRIM_GREEN, stations)
        self.band(c, v, 0.02, lambda s: deck_h(s) - 1.9, lambda s: deck_h(s) - 2.3,
                  TRIM_GREEN_D, stations)

        # car deck we look down onto
        deck_pts = [v.p(s, -beam(s), deck_h(s)) for s in stations]
        deck_pts += [v.p(s, beam(s), deck_h(s)) for s in reversed(stations)]
        c.polygon(deck_pts, DECK)
        for s in stations:
            x, y = v.p(s, beam(s), deck_h(s))
            c.px(x, y, DECK_EDGE)

        # raked stem: the brightest edge in the frame
        for i in range(12):
            h = i / 11 * deck_h(1.0)
            x, y = v.p(1.0, BOW_HALF, h)
            c.px(x, y, HULL_LIT)
            c.px(x - 1, y, HULL_WHITE)
        x0, y0 = v.p(0.99, -BOW_HALF, deck_h(1.0))
        x1, y1 = v.p(0.99, BOW_HALF, deck_h(1.0))
        c.line(x0, y0, x1, y1, DECK_EDGE)

    # ---------------------------------------------------------- deckhouse ----
    def box(self, c, v, s0, s1, w0, w1, h0, h1, near, front, top):
        """A deckhouse block: bow-facing face, near-side face, roof."""
        v.quad((s1, w0, h0), (s1, w1, h0), (s1, w1, h1), (s1, w0, h1), front, c)
        v.quad((s0, w1, h0), (s1, w1, h0), (s1, w1, h1), (s0, w1, h1), near, c)
        v.quad((s0, w0, h1), (s1, w0, h1), (s1, w1, h1), (s0, w1, h1), top, c)
        # silhouette edges: without these the white planes merge at 64px
        for a, b in (((s0, w1, h1), (s1, w1, h1)),
                     ((s0, w1, h0), (s1, w1, h0)),
                     ((s0, w1, h0), (s0, w1, h1)),
                     ((s1, w1, h0), (s1, w1, h1))):
            x0, y0 = v.p(*a)
            x1, y1 = v.p(*b)
            c.line(x0, y0, x1, y1, OUTLINE)

    def windows(self, c, v, s0, s1, w, h0, rows, seed, spacing=0.025):
        """Window band on the near-side face; a few cabins are lit."""
        s = s0
        while s < s1 - spacing:
            for row in range(rows):
                y0 = h0 + row * 1.6
                lit = noise(int(s * 100) * 7 + row * 31 + seed) > 0.7
                col = WINDOW_LIT if lit else WINDOW
                v.quad((s, w, y0), (s + spacing * 0.6, w, y0),
                       (s + spacing * 0.6, w, y0 + 1.0), (s, w, y0 + 1.0), col, c)
            s += spacing

    def front_windows(self, c, v, s, w0, w1, h0, h1, cols, seed):
        step = (w1 - w0) / cols
        for i in range(cols):
            wa = w0 + i * step + step * 0.18
            wb = wa + step * 0.64
            lit = noise(i * 17 + seed) > 0.6
            col = WINDOW_LIT if lit else WINDOW
            v.quad((s, wa, h0), (s, wb, h0), (s, wb, h1), (s, wa, h1), col, c)

    def draw_deckhouse(self, c, v, t):
        # main passenger cabin
        self.box(c, v, 0.10, 0.70, -0.7, 0.7, DECK_H, CABIN_H,
                 CABIN_WHITE, CABIN_SHADE, ROOF)
        self.windows(c, v, 0.12, 0.69, 0.69, DECK_H + 0.8, 2, 3, spacing=0.032)
        # dark edges so the white planes stay separate at 64px
        x0, y0 = v.p(0.10, 0.7, CABIN_H)
        x1, y1 = v.p(0.70, 0.7, CABIN_H)
        c.line(x0, y0, x1, y1, ROOF_EDGE)
        x0, y0 = v.p(0.10, 0.7, DECK_H)
        x1, y1 = v.p(0.70, 0.7, DECK_H)
        c.line(x0, y0, x1, y1, ROOF_EDGE)

        # pilothouse forward, narrower than the cabin and clear of the bow
        self.box(c, v, 0.54, 0.70, -0.45, 0.45, CABIN_H, PILOT_H,
                 CABIN_WHITE, CABIN_SHADE, ROOF)
        self.windows(c, v, 0.56, 0.69, 0.44, CABIN_H + 0.9, 1, 5, spacing=0.04)
        x0, y0 = v.p(0.54, 0.45, PILOT_H)
        x1, y1 = v.p(0.70, 0.45, PILOT_H)
        c.line(x0, y0, x1, y1, ROOF_EDGE)
        x0, y0 = v.p(0.55, 0.8, PILOT_H - 0.5)
        x1, y1 = v.p(0.76, 0.8, PILOT_H - 0.5)
        c.line(x0, y0, x1, y1, MAST)

        # deck housing amidships, green band at the cap
        self.box(c, v, 0.30, 0.40, -0.16, 0.16, CABIN_H, FUNNEL_H,
                 FUNNEL_LIT, FUNNEL, blend(FUNNEL, MAST, 0.3))
        v.quad((0.3, 0.16, FUNNEL_H - 0.7), (0.4, 0.16, FUNNEL_H - 0.7),
               (0.4, 0.16, FUNNEL_H), (0.3, 0.16, FUNNEL_H), TRIM_GREEN, c)
        v.quad((0.4, -0.16, FUNNEL_H - 0.7), (0.4, 0.16, FUNNEL_H - 0.7),
               (0.4, 0.16, FUNNEL_H), (0.4, -0.16, FUNNEL_H), TRIM_GREEN_D, c)

        # radar mast above the pilothouse
        x0, y0 = v.p(0.64, 0.0, PILOT_H)
        c.line(x0, y0, x0 + 1, y0 - 4, MAST)
        c.px(x0 - 1, y0 - 4, MAST)
        c.px(x0 + 2, y0 - 4, MAST)


    # --------------------------------------------------------------- water ----
    def draw_contact(self, c, v, frame):
        """Foam along the waterline and the crest peeling off the stem."""
        for s in [i / 24 for i in range(25)]:
            x, y = v.p(s, beam(s), 0.0)
            r = noise(int(s * 100) * 3 + frame)
            if r > 0.5:
                c.px(x, y, FOAM if r > 0.8 else CREST)
            c.px(x, y + 1, blend(CREST, WATER_NEAR, 0.6))

        bx, by = v.p(1.0, BOW_HALF, 0.0)
        for i in range(14):
            x = bx - 5 + i
            h = int(round(math.sin((i + 1) / 15 * math.pi) * 4))
            for dy in range(h):
                c.px(x, by - dy, FOAM if dy < 2 else blend(CREST, WATER_MID, 0.3))
            if i % 3 == 0:
                c.px(x, by - h - 1, blend(FOAM, CREST, 0.5))
        # wash running aft along the near side
        for i in range(11):
            x = bx - 5 - i
            y = by + 1 + int(i * 0.4)
            c.px(x, y, FOAM if noise(int(x) * 3 + frame) > 0.4 else CREST)

    def draw_wake(self, c, v, t, frame):
        sx, sy = v.p(0.0, beam(0.0), 0.0)
        for k in range(18):
            off = loop_scroll(t, 24, 2, noise(k * 9 + 1) * 24)
            x = sx - 3 - off
            y = sy + 1 + int(noise(k * 9 + 2) * 5)
            ln = 2 + int(noise(k * 9 + 3) * 4)
            col = FOAM if noise(k * 9 + 4) > 0.45 else CREST
            c.hline(x, x + ln, y, col)
            if noise(k * 9 + 5) > 0.6:
                c.px(x, y - 1, blend(col, WATER_MID, 0.5))

    def draw_spray(self, c, v, t):
        bx, by = v.p(1.0, BOW_HALF, 0.7)
        for k in range(54):
            life = (t * 4 + noise(k * 13)) % 1.0
            if life < 0.06:
                continue
            ang = -0.1 - noise(k * 13 + 1) * 1.2
            speed = 16 + noise(k * 13 + 2) * 18
            x = bx + math.cos(ang) * speed * life
            y = by + math.sin(ang) * speed * life + 24 * life * life
            col = SPRAY if life < 0.4 else blend(SPRAY, WATER_MID, (life - 0.4) / 0.6)
            c.px(x, y, col)
            if life < 0.3 and noise(k * 13 + 3) > 0.5:
                c.px(x + 1, y, col)
                c.px(x, y - 1, col)

        pulse = 3 + int(round(2 * max(0.0, math.sin(t * 2 * math.pi))))
        for i in range(pulse + 1):
            c.px(bx - 1, by - i, SPRAY if i % 2 == 0 else FOAM)

    # -------------------------------------------------------------- render ----
    def render(self, c, t, frame):
        bob = math.sin(t * 2 * math.pi + 0.4) * 0.9
        pitch = math.sin(t * 2 * math.pi) * 0.8
        roll = math.sin(t * 2 * math.pi + 1.3) * 0.7
        v = View(bob=bob, pitch=pitch, roll=roll)

        draw_sky(c, t)
        draw_city(c)
        draw_lightning(c, frame)
        draw_water(c, t, frame)
        self.draw_hull(c, v)
        self.draw_deckhouse(c, v, t)
        draw_water_near(c, t, frame)
        self.draw_contact(c, v, frame)
        self.draw_wake(c, v, t, frame)
        self.draw_spray(c, v, t)
