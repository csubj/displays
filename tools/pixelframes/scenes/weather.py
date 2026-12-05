"""Weather conditions and the lighting each one implies.

One `Condition` per weather type the ferry animation has a variant for. A
condition is pure data: how much cloud, what falls from it, how far you can
see, how hard the wind blows. `look(condition, night)` turns it into the
palette the backdrop and the vessel are painted with, so every variant shares
one drawing path and differs only in these numbers.

The condition names are the public keys: they become the asset file names
(`<name>-day.gif`, `<name>-night.gif`) and the keys of the manifest displayd
reads. `wmo` lists the WMO weather-interpretation codes (the `weather_code`
that Open-Meteo and most forecast feeds return) that map onto each condition.
`windy` has no WMO code: pick it from wind speed instead (see `WINDY_KPH`).
"""

from __future__ import annotations

from dataclasses import dataclass, field

from canvas import blend

# Sustained wind at or above this speed selects `windy` over a calm condition
# (one of WINDY_OVERRIDES); wet or foggy conditions keep their own variant.
WINDY_KPH = 40
WINDY_OVERRIDES = ("clear", "partly-cloudy", "cloudy")


@dataclass(frozen=True)
class Condition:
    name: str
    label: str
    clouds: str            # none | cumulus | streaks | overcast | storm
    cover: float = 0.0     # 0..1, how much of the sky the clouds take
    precip: str = ""       # "" | drizzle | rain | downpour | snow
    fog: float = 0.0       # 0..1, ground fog density
    haze: float = 0.25     # 0..1, how much distance washes out the skyline
    wind: float = 0.2      # 0..1, drives chop, rain slant, cloud speed, roll
    lightning: bool = False
    celestial: bool = False    # sun / moon and stars visible
    rainier: bool = False      # the mountain shows through
    wmo: tuple[int, ...] = field(default_factory=tuple)
    # Special (manual) conditions: no WMO code and never chosen from a
    # forecast; displayd shows them only when explicitly triggered. `special`
    # names the effect in scenes/specials.py.
    special: str = ""
    palette: str = ""      # sky/light palette key, default `name`
    # Holiday conditions: no WMO code; displayd shows one for the whole local
    # day on every date that matches `dates` (MM-DD, YYYY-MM-DD, MM-N-DOW or
    # MM-last-DOW; see internal/animset/dates.go). `holiday` names the effect
    # in scenes/holidays.py.
    holiday: str = ""
    dates: tuple[str, ...] = field(default_factory=tuple)

    @property
    def manual(self) -> bool:
        return bool(self.special)


CONDITIONS: list[Condition] = [
    Condition("clear", "Clear", "none", celestial=True, rainier=True,
              haze=0.18, wind=0.15, wmo=(0, 1)),
    Condition("partly-cloudy", "Partly cloudy", "cumulus", cover=0.45,
              celestial=True, rainier=True, haze=0.24, wind=0.25, wmo=(2,)),
    Condition("cloudy", "Cloudy", "overcast", cover=1.0, haze=0.4,
              wind=0.25, wmo=(3,)),
    Condition("fog", "Fog", "overcast", cover=1.0, fog=0.75, haze=0.88,
              wind=0.05, wmo=(45, 48)),
    Condition("drizzle", "Drizzle", "overcast", cover=1.0, precip="drizzle",
              haze=0.5, wind=0.25, wmo=(51, 53, 55, 56, 57)),
    Condition("rain", "Rain", "overcast", cover=1.0, precip="rain",
              haze=0.6, wind=0.45, wmo=(61, 63, 65, 66, 67, 80, 81, 82)),
    Condition("thunderstorm", "Thunderstorm", "storm", cover=1.0,
              precip="downpour", lightning=True, haze=0.62, wind=0.8,
              wmo=(95, 96, 99)),
    Condition("snow", "Snow", "overcast", cover=1.0, precip="snow",
              haze=0.58, wind=0.15, wmo=(71, 73, 75, 77, 85, 86)),
    Condition("windy", "Windy", "streaks", cover=0.35, celestial=True,
              rainier=True, haze=0.22, wind=1.0),
]

# Rare, silly and supernatural events. Each one keeps the day/night split: the
# palette key picks a day and a night sky, and every effect checks lk.night.
SPECIALS: list[Condition] = [
    Condition("meteors", "Meteor shower", "none", celestial=True, rainier=True,
              haze=0.2, wind=0.2, special="meteors"),
    Condition("lake-of-fire", "Lake of fire", "overcast", cover=0.6, haze=0.55,
              wind=0.35, special="lake-of-fire", palette="inferno"),
    Condition("ufo-attack", "UFO attack", "none", celestial=True, haze=0.22,
              wind=0.2, special="ufo-attack"),
    Condition("kraken", "Kraken", "storm", cover=1.0, haze=0.6, wind=0.7,
              lightning=True,
              special="kraken", palette="rain"),
    Condition("rubber-duck", "Giant rubber duck", "cumulus", cover=0.35,
              celestial=True, haze=0.2, wind=0.2, special="rubber-duck",
              palette="partly-cloudy"),
    Condition("rainier-eruption", "Rainier erupts", "none", rainier=True,
              haze=0.3, wind=0.3, special="rainier-eruption", palette="ashfall"),
    Condition("ghost-ferry", "Ghost ferry", "overcast", cover=0.7, fog=0.25,
              haze=0.5, wind=0.05, special="ghost-ferry", palette="spectral"),
    Condition("frog-rain", "Raining frogs", "overcast", cover=1.0, haze=0.5,
              wind=0.25, special="frog-rain", palette="drizzle"),
]

# Lunar New Year has no fixed Gregorian rule, so it lists each year's date
# (Hong Kong Observatory / lunarkanji.com tables). Extend it before 2041.
LUNAR_NEW_YEAR = (
    "2025-01-29", "2026-02-17", "2027-02-06", "2028-01-26", "2029-02-13", "2030-02-03",
    "2031-01-23", "2032-02-11", "2033-01-31", "2034-02-19", "2035-02-08", "2036-01-28",
    "2037-02-15", "2038-02-04", "2039-01-24", "2040-02-12",
)

# Holidays that suit a ferry on Elliott Bay: fireworks over the water, a ship
# dressed in flags or lights, the Christmas Ships. Each one is the idle image
# for the whole day and night of its dates. Manifest order breaks ties.
HOLIDAYS: list[Condition] = [
    Condition("new-year", "New Year", "none", celestial=True, rainier=True,
              haze=0.2, wind=0.15, holiday="new-year", palette="clear",
              dates=("12-31", "01-01")),
    Condition("lunar-new-year", "Lunar New Year", "none", celestial=True,
              rainier=True, haze=0.22, wind=0.15, holiday="lunar-new-year",
              palette="clear", dates=LUNAR_NEW_YEAR),
    Condition("valentines", "Valentine's Day", "cumulus", cover=0.3, haze=0.22,
              wind=0.15, holiday="valentines", palette="valentine",
              dates=("02-14",)),
    Condition("st-patricks", "St. Patrick's Day", "cumulus", cover=0.4,
              celestial=True, rainier=True, haze=0.24, wind=0.25,
              holiday="st-patricks", palette="partly-cloudy", dates=("03-17",)),
    # Seattle Pride Parade: the last Sunday in June.
    Condition("pride", "Pride", "cumulus", cover=0.3, celestial=True,
              rainier=True, haze=0.2, wind=0.2, holiday="pride",
              palette="partly-cloudy", dates=("06-last-sun",)),
    Condition("independence-day", "Fourth of July", "none", celestial=True,
              rainier=True, haze=0.2, wind=0.2, holiday="independence-day",
              palette="clear", dates=("07-04",)),
    Condition("halloween", "Halloween", "none", fog=0.15, haze=0.35, wind=0.1,
              holiday="halloween", palette="halloween", dates=("10-31",)),
    Condition("christmas", "Christmas", "overcast", cover=1.0, precip="snow",
              haze=0.4, wind=0.1, holiday="christmas", palette="snow",
              dates=("12-24", "12-25")),
]

ALL_CONDITIONS: list[Condition] = CONDITIONS + SPECIALS + HOLIDAYS
BY_NAME = {c.name: c for c in ALL_CONDITIONS}


def scale(col, k):
    """Per-channel multiply: `k` is a scalar or an (r, g, b) light colour 0..1."""
    if isinstance(k, (int, float)):
        k = (k, k, k)
    return (min(255, int(col[0] * k[0])), min(255, int(col[1] * k[1])),
            min(255, int(col[2] * k[2])))


@dataclass(frozen=True)
class Look:
    """Everything a frame needs to know about the light it is painted in."""
    cond: Condition
    night: bool
    sky: tuple             # gradient stops, zenith first, horizon last
    light: tuple           # ambient light multiplier for lit surfaces
    cloud_hi: tuple        # sunlit / glow side of clouds
    cloud_lo: tuple        # shadowed underside of clouds
    water_far: tuple
    water_near: tuple
    wave_hi: tuple         # crest highlight (reflected sky)
    wave_lo: tuple         # trough
    fog_col: tuple

    @property
    def horizon(self):
        return self.sky[-1]

    def lit(self, col):
        return scale(col, self.light)


# Sky gradient stops per (condition, night). Night overcast picks up the warm
# glow of the city's lights, as low cloud over Seattle does.
_SKY_DAY = {
    "clear": [(44, 104, 178), (72, 134, 200), (124, 176, 220), (184, 214, 232)],
    "partly-cloudy": [(52, 108, 176), (82, 138, 198), (134, 178, 214), (188, 212, 226)],
    "cloudy": [(118, 126, 138), (138, 146, 156), (158, 164, 172), (176, 182, 188)],
    "fog": [(168, 174, 178), (180, 186, 188), (192, 196, 198), (202, 206, 206)],
    "drizzle": [(106, 114, 126), (124, 132, 142), (142, 148, 156), (160, 166, 172)],
    "rain": [(74, 82, 96), (92, 100, 112), (112, 120, 130), (132, 140, 148)],
    "thunderstorm": [(34, 36, 50), (48, 52, 66), (70, 74, 86), (98, 102, 110)],
    "snow": [(150, 154, 164), (168, 172, 180), (186, 190, 196), (204, 208, 212)],
    "windy": [(48, 110, 184), (78, 140, 204), (130, 180, 222), (186, 214, 232)],
    "meteors": [(44, 104, 178), (72, 134, 200), (124, 176, 220), (184, 214, 232)],
    "ufo-attack": [(60, 112, 170), (92, 142, 196), (150, 186, 214), (206, 222, 220)],
    "inferno": [(70, 26, 22), (122, 44, 24), (186, 80, 30), (236, 150, 60)],
    "ashfall": [(92, 80, 74), (128, 106, 90), (170, 132, 100), (210, 164, 112)],
    "spectral": [(146, 160, 156), (166, 180, 174), (186, 198, 190), (204, 214, 204)],
    "valentine": [(116, 132, 196), (176, 156, 206), (232, 176, 204), (250, 208, 214)],
    "halloween": [(84, 70, 120), (140, 90, 120), (206, 120, 90), (246, 168, 92)],
}
_SKY_NIGHT = {
    "clear": [(4, 7, 20), (10, 16, 36), (20, 30, 56), (38, 50, 78)],
    "partly-cloudy": [(6, 9, 22), (12, 18, 38), (24, 32, 56), (44, 52, 76)],
    "cloudy": [(20, 20, 28), (30, 28, 36), (44, 40, 46), (66, 58, 60)],
    "fog": [(46, 46, 52), (58, 58, 62), (72, 70, 70), (92, 86, 80)],
    "drizzle": [(18, 20, 28), (26, 28, 36), (38, 38, 46), (56, 52, 58)],
    "rain": [(14, 16, 24), (20, 22, 32), (30, 32, 42), (46, 46, 56)],
    "thunderstorm": [(8, 8, 16), (14, 14, 24), (22, 22, 34), (34, 34, 48)],
    "snow": [(36, 36, 44), (48, 46, 54), (64, 60, 66), (86, 80, 82)],
    "windy": [(4, 8, 22), (10, 18, 38), (22, 32, 58), (40, 52, 80)],
    "meteors": [(2, 4, 16), (8, 12, 32), (18, 24, 52), (34, 42, 72)],
    "ufo-attack": [(4, 6, 18), (10, 14, 34), (20, 26, 50), (34, 44, 66)],
    "inferno": [(18, 4, 6), (40, 8, 8), (84, 18, 10), (150, 40, 14)],
    "ashfall": [(14, 8, 10), (30, 14, 14), (62, 24, 16), (116, 42, 20)],
    "spectral": [(6, 18, 20), (10, 30, 30), (18, 46, 42), (30, 66, 56)],
    "valentine": [(14, 6, 30), (30, 10, 46), (58, 18, 64), (92, 34, 82)],
    "halloween": [(10, 4, 22), (24, 8, 40), (46, 16, 54), (84, 34, 50)],
}

_LIGHT_DAY = {
    "clear": (1.0, 0.98, 0.93), "partly-cloudy": (0.96, 0.95, 0.92),
    "cloudy": (0.80, 0.82, 0.84), "fog": (0.84, 0.86, 0.87),
    "drizzle": (0.74, 0.76, 0.79), "rain": (0.62, 0.65, 0.69),
    "thunderstorm": (0.44, 0.46, 0.52), "snow": (0.86, 0.87, 0.90),
    "windy": (1.0, 0.98, 0.94),
    "meteors": (1.0, 0.96, 0.90), "ufo-attack": (0.96, 0.98, 0.94),
    "inferno": (1.0, 0.62, 0.46), "ashfall": (0.86, 0.72, 0.60),
    "spectral": (0.82, 0.88, 0.86),
    "valentine": (1.0, 0.92, 0.94), "halloween": (0.92, 0.78, 0.66),
}
_LIGHT_NIGHT = {
    "clear": (0.30, 0.34, 0.46), "partly-cloudy": (0.29, 0.32, 0.43),
    "cloudy": (0.30, 0.29, 0.31), "fog": (0.34, 0.34, 0.35),
    "drizzle": (0.27, 0.27, 0.30), "rain": (0.24, 0.24, 0.28),
    "thunderstorm": (0.19, 0.19, 0.24), "snow": (0.40, 0.39, 0.42),
    "windy": (0.30, 0.34, 0.46),
    "meteors": (0.32, 0.34, 0.46), "ufo-attack": (0.30, 0.36, 0.42),
    "inferno": (0.66, 0.30, 0.20), "ashfall": (0.46, 0.24, 0.18),
    "spectral": (0.22, 0.34, 0.32),
    "valentine": (0.32, 0.24, 0.38), "halloween": (0.36, 0.26, 0.30),
}

# Deep water tint, mixed with the sky it reflects.
_DEEP_DAY = (18, 52, 66)
_DEEP_NIGHT = (3, 9, 16)


def look(cond: Condition, night: bool) -> Look:
    key = cond.palette or cond.name
    sky = (_SKY_NIGHT if night else _SKY_DAY)[key]
    light = (_LIGHT_NIGHT if night else _LIGHT_DAY)[key]
    deep = _DEEP_NIGHT if night else _DEEP_DAY
    hz = sky[-1]

    if night:
        cloud_hi = blend(hz, (110, 98, 96), 0.35)
        cloud_lo = blend(sky[0], (0, 0, 0), 0.25)
    elif cond.clouds in ("cumulus", "streaks"):
        cloud_hi = (246, 246, 244)
        cloud_lo = (176, 186, 202)
    else:
        cloud_hi = blend(sky[1], (255, 255, 255), 0.18)
        cloud_lo = blend(sky[0], (0, 0, 0), 0.12)

    water_far = blend(hz, deep, 0.38)
    water_near = blend(sky[1], deep, 0.78)
    wave_hi = blend(hz, (255, 255, 255), 0.12 if not night else 0.0)
    wave_lo = blend(water_near, (0, 0, 0), 0.3)
    fog_col = blend(hz, (255, 255, 255), 0.06 if not night else 0.0)
    return Look(cond, night, tuple(sky), light, cloud_hi, cloud_lo,
                water_far, water_near, wave_hi, wave_lo, fog_col)
