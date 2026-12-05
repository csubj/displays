#!/usr/bin/env python3
"""Render the whole seattle-ferry weather set and the manifest displayd reads.

    python3 tools/pixelframes/weather_set.py --out assets/animations/seattle-ferry

Writes, inside --out:

    manifest.json              condition -> {day, night} file map, WMO codes
    <condition>-day.gif        one looping GIF per condition and time of day
    <condition>-night.gif
    previews/<variant>.png     frame 0, upscaled, for review
    contact-sheet.png          every variant side by side (with --sheet)

The manifest is the contract with displayd: file names are derived from the
condition name, never hard-coded on the Go side.
"""

from __future__ import annotations

import argparse
import json
import sys
from concurrent.futures import ProcessPoolExecutor
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import animation  # noqa: E402
import output  # noqa: E402
from scenes import get_scene  # noqa: E402
from scenes.ferry import variant_name  # noqa: E402
from scenes.weather import ALL_CONDITIONS as CONDITIONS, WINDY_KPH, WINDY_OVERRIDES  # noqa: E402

SET_NAME = "seattle-ferry"
DEFAULT_CONDITION = "cloudy"   # it is Seattle


def file_name(condition: str, night: bool) -> str:
    return f"{condition}-{'night' if night else 'day'}.gif"


def render_one(job):
    cond, night, frames_total = job
    scene = get_scene(variant_name(cond, night))
    w, h = scene.native_size
    frames = animation.render_frames(scene, frames_total, w, h)
    return cond, night, frames, scene.default_delay_ms


def build_manifest(frames_total: int, delay_ms: int) -> dict:
    return {
        "set": SET_NAME,
        "description": "WSF ferry crossing Elliott Bay, one loop per weather condition and time of day; manual conditions are shown only when triggered, holidays for the whole day of their dates",
        "width": 64,
        "height": 64,
        "frames": frames_total,
        "frame_delay_ms": delay_ms,
        "default_condition": DEFAULT_CONDITION,
        "windy_kph": WINDY_KPH,
        "windy_overrides": list(WINDY_OVERRIDES),
        "conditions": [
            {
                "name": c.name,
                "label": c.label,
                "wmo_codes": list(c.wmo),
                **({"manual": True} if c.manual else {}),
                **({"dates": list(c.dates)} if c.dates else {}),
                "variants": {
                    "day": file_name(c.name, False),
                    "night": file_name(c.name, True),
                },
            }
            for c in CONDITIONS
        ],
    }


def contact_sheet(path, renders, scale=3, gap=4, cols=6):
    renders = list(renders)
    tiles = [(c, n, f[0]) for c, n, f, _ in renders]
    size = 64 * scale
    rows = (len(tiles) + cols - 1) // cols
    W = cols * size + (cols + 1) * gap
    H = rows * size + (rows + 1) * gap
    sheet = bytearray(bytes((24, 24, 28)) * (W * H))
    for i, (_, _, px) in enumerate(tiles):
        ox = gap + (i % cols) * (size + gap)
        oy = gap + (i // cols) * (size + gap)
        for y in range(64):
            for x in range(64):
                j = (y * 64 + x) * 3
                col = px[j:j + 3]
                for dy in range(scale):
                    row = (oy + y * scale + dy) * W
                    for dx in range(scale):
                        k = (row + ox + x * scale + dx) * 3
                        sheet[k:k + 3] = col
    output.write_png(path, bytes(sheet), W, H, scale=1)


def main(argv=None) -> int:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--frames", type=int, default=animation.MAX_FRAMES)
    p.add_argument("--only", help="comma-separated condition names to render (default: all)")
    p.add_argument("--sheet", action="store_true", help="also write contact-sheet.png")
    p.add_argument("--preview-scale", type=int, default=4)
    args = p.parse_args(argv)

    names = [c.name for c in CONDITIONS]
    if args.only:
        wanted = [n.strip() for n in args.only.split(",") if n.strip()]
        unknown = sorted(set(wanted) - set(names))
        if unknown:
            print(f"weather_set: unknown condition(s): {', '.join(unknown)}", file=sys.stderr)
            return 2
        names = wanted

    jobs = [(n, night, args.frames) for n in names for night in (False, True)]
    with ProcessPoolExecutor() as pool:
        renders = list(pool.map(render_one, jobs))

    out = args.out
    (out / "previews").mkdir(parents=True, exist_ok=True)
    delay = renders[0][3]
    for cond, night, frames, delay_ms in renders:
        gif = out / file_name(cond, night)
        output.write_gif(gif, frames, 64, 64, delay_ms)
        prev = out / "previews" / (gif.stem + ".png")
        output.write_png(prev, frames[0], 64, 64, scale=args.preview_scale)
        print(f"wrote {gif} ({gif.stat().st_size} bytes, {len(frames)} frames)")

    if not args.only:
        manifest = out / "manifest.json"
        manifest.write_text(json.dumps(build_manifest(args.frames, delay), indent=2) + "\n")
        print(f"wrote {manifest}")
    if args.sheet:
        contact_sheet(out / "contact-sheet.png", renders)
        print(f"wrote {out / 'contact-sheet.png'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
