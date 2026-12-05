# pixelframes

Generates looping pixel-art animations for the Divoom Pixoo-64: it renders raw
RGB24 frames, writes a looping GIF asset, and emits the JSON body that
`POST /v1/devices/{name}/frames` accepts. Pure Python standard library — no
Pillow, no numpy, nothing to install.

```bash
# render one ferry variant
python3 tools/pixelframes/pixelframes.py --scene seattle-ferry-rain-night --out out

# render and push it to a running displayd (the panel's LAN address)
python3 tools/pixelframes/pixelframes.py --scene seattle-ferry-clear-day --out out \
  --upload http://10.0.0.61:8080/v1/devices/pixoo-64/frames

# rebuild the whole weather set + manifest (what `make animations` runs)
python3 tools/pixelframes/weather_set.py --out assets/animations/seattle-ferry --sheet

# see what scenes exist
python3 tools/pixelframes/pixelframes.py --list-scenes
```

Outputs in `--out`: `<scene>.gif` (the reusable asset), `<scene>.frames.json`
(the upload payload), and `<scene>-f000.png` previews (use `--preview 0,13,27`
for several frames, `--preview-scale` to change the upscale).

## Limits this tool respects

- **40 frames maximum.** The Pixoo firmware tolerates at most 40 frames per
  upload; displayd rejects more, and so does this tool.
- **64x64, RGB24.** Each frame is `width*height*3` bytes, row-major.
- **Delay.** `--delay-ms` is the per-frame delay the panel plays back at;
  displayd clamps anything above 1000 ms.
- **Pacing.** An upload takes roughly 200 ms per frame inside displayd, so a
  40-frame animation takes about 8 s to land on the panel.
- **Loop seam.** The panel restarts the animation from frame 0, so scenery that
  scrolls has to complete a whole number of passes per loop. Use
  `canvas.loop_scroll` and `canvas.loop_phase` rather than a free-running clock;
  they return to their starting position exactly at `t = 1`. The built-in scene
  does this throughout, which is why the loop has no jump.

## Layout

```
pixelframes.py        CLI (render, previews, GIF, payload, optional upload)
weather_set.py        renders every ferry variant + manifest.json + contact sheet
animation.py          Scene contract and frame rendering
canvas.py             Canvas primitives, deterministic + value noise, loop helpers
output.py             PNG, GIF89a encoder, payload, upload
scenes/__init__.py    scene registry
scenes/weather.py     the weather conditions and the light each one implies
scenes/sound.py       Elliott Bay backdrop: sky, skyline, water, rain/snow/fog
scenes/ferry.py       WSF Olympic-class ferry; registers one scene per variant
scenes/specials.py    trigger-only specials (meteors, kraken, ...)
scenes/holidays.py    holiday dressings (fireworks, lights, flags, ...)
scenes/ferry_34.py    Seattle ferry, 3/4 view (oblique camera, perspective)
scenes/puget.py       storm backdrop used by the 3/4 scene
```

## Adding a scene

Drop a module in `scenes/` that registers itself, and import it from
`scenes/__init__.py`:

```python
from animation import Scene
from scenes import register
from canvas import loop_scroll, noise

@register
class WavesScene(Scene):
    name = "waves"
    description = "night swell, no vessel"
    native_size = (64, 64)
    default_frames = 40
    default_delay_ms = 90

    def render(self, canvas, t, frame):
        # draw one frame; t runs from 0 up to (but not including) 1
        ...
```

`render` gets a cleared canvas and the frame index. Keep it deterministic: use
`canvas.noise(seed)` instead of `random`, so regenerating an asset produces the
same bytes and the loop seam stays testable.

## Assets in this repo

`assets/animations/seattle-ferry/` is the weather set. Every condition in
`scenes/weather.py` has a `<condition>-day.gif` and `<condition>-night.gif`
(40 frames, 100 ms), and `manifest.json` lists them with the WMO weather codes
each one covers:

| Condition | WMO codes | What changes |
| --- | --- | --- |
| `clear` | 0, 1 | sun and glitter path / moon, stars; Rainier visible |
| `partly-cloudy` | 2 | soft cumulus, still sun or moon |
| `cloudy` | 3 | full overcast deck drifting, flat light |
| `fog` | 45, 48 | skyline lost in fog, banks drifting over the water |
| `drizzle` | 51-57 | overcast, fine sparse drizzle |
| `rain` | 61-67, 80-82 | slanted rain, rings on the water |
| `thunderstorm` | 95-99 | storm deck, rain shafts, downpour, lightning strike |
| `snow` | 71-77, 85, 86 | falling snow, snow on decks and roofs |
| `windy` | none (wind >= `windy_kph`) | racing clouds, whitecaps, more roll |

The set also holds trigger-only specials (`scenes/specials.py`) and dated
holidays (`scenes/holidays.py`: `new-year`, `lunar-new-year`, `valentines`,
`st-patricks`, `pride`, `independence-day`, `halloween`, `christmas`). A
holiday is a `Condition` with `holiday=` (its effect) and `dates=` (written to
the manifest as `"dates"`; see the main README for the syntax). Lunar New Year
lists one date per year through 2040 in `LUNAR_NEW_YEAR`.

Scene names are `seattle-ferry-<condition>-<day|night>`. Add a condition by
adding a `Condition` and its sky/light entries in `scenes/weather.py`, then run
`make animations`: the scenes, file names and manifest follow from that list.
The house ferry is electric: no exhaust from the stack in any variant.

The 3/4 scene (`seattle-ferry-34`) is not part of the set; render it with
`pixelframes.py` as before.

The GIF is for reference, hosting and the roadmap's "upload a GIF" path. The
panel itself is fed the `.frames.json` payload, because the panel must be able
to fetch a GIF URL from the LAN and a cluster pod is not reachable that way.
