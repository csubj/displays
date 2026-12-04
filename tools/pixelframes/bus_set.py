#!/usr/bin/env python3
"""Render the bus board background set and the manifest displayd reads.

    python3 tools/pixelframes/bus_set.py --out assets/animations

Writes one set per livery: assets/animations/bus-board/ (green Metro coach)
and assets/animations/bus-board-rapidride/ (red RapidRide coach). Inside each:

    manifest.json              condition -> {day, night} file map, WMO codes
    <condition>-day.gif        one looping 20-frame GIF per condition and time
    <condition>-night.gif      of day
    previews/<variant>.png     frame 0, upscaled, for review
    contact-sheet.png          every variant side by side (with --sheet)

The manifest has the same shape as the seattle-ferry set's, so displayd's
animset loader reads both. Its WMO codes cover every code the ferry set maps,
so the weather idle loop's reading picks a board backdrop directly. Rows
`board_top`..63 are identical in every frame; displayd draws the arrivals
there.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import animation  # noqa: E402
import output  # noqa: E402
from scenes import get_scene  # noqa: E402
from scenes.bus import (BOARD_CONDITIONS, BOARD_TOP, BOARD_WMO, DELAY_MS,  # noqa: E402
                        FRAMES, LIVERIES, set_name, variant_name)
from weather_set import contact_sheet  # noqa: E402

DEFAULT_CONDITION = "cloudy"
LABELS = {"clear": "Clear", "cloudy": "Cloudy", "rain": "Rain", "snow": "Snow", "fog": "Fog"}


def file_name(condition: str, night: bool) -> str:
    return f"{condition}-{'night' if night else 'day'}.gif"


def build_manifest(livery: str) -> dict:
    coach = {"metro": "a green Metro coach", "rapidride": "a red RapidRide coach"}[livery]
    return {
        "set": set_name(livery),
        "description": f"Bus board backdrops: {coach} at the curb, the skyline and the weather "
                       "in rows 0..17; rows 18..63 are a static panel for the arrival rows",
        "width": 64,
        "height": 64,
        "frames": FRAMES,
        "frame_delay_ms": DELAY_MS,
        "board_top": BOARD_TOP,
        "default_condition": DEFAULT_CONDITION,
        "windy_kph": 0,
        "windy_overrides": [],
        "conditions": [
            {
                "name": c,
                "label": LABELS[c],
                "wmo_codes": list(BOARD_WMO[c]),
                "variants": {"day": file_name(c, False), "night": file_name(c, True)},
            }
            for c in BOARD_CONDITIONS
        ],
    }


def check_static_board(frames: list[bytes], name: str) -> None:
    """Fail when any board row differs between frames: displayd relies on
    those pixels holding still under the countdowns."""
    start = BOARD_TOP * 64 * 3
    first = frames[0][start:]
    for i, f in enumerate(frames[1:], 1):
        if f[start:] != first:
            raise SystemExit(f"bus_set: {name}: frame {i} changes the static board area")


def main(argv=None) -> int:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--sheet", action="store_true", help="also write contact-sheet.png")
    p.add_argument("--preview-scale", type=int, default=4)
    args = p.parse_args(argv)

    for livery in LIVERIES:
        out = args.out / set_name(livery)
        (out / "previews").mkdir(parents=True, exist_ok=True)
        renders = []
        for cond in BOARD_CONDITIONS:
            for night in (False, True):
                scene = get_scene(variant_name(cond, night, livery))
                frames = animation.render_frames(scene, FRAMES, 64, 64)
                check_static_board(frames, scene.name)
                gif = out / file_name(cond, night)
                output.write_gif(gif, frames, 64, 64, DELAY_MS)
                output.write_png(out / "previews" / (gif.stem + ".png"), frames[0], 64, 64,
                                 scale=args.preview_scale)
                renders.append((cond, night, frames, DELAY_MS))
                print(f"wrote {gif} ({gif.stat().st_size} bytes, {len(frames)} frames)")
        manifest = out / "manifest.json"
        manifest.write_text(json.dumps(build_manifest(livery), indent=2) + "\n")
        print(f"wrote {manifest}")
        if args.sheet:
            contact_sheet(out / "contact-sheet.png", renders, cols=5)
            print(f"wrote {out / 'contact-sheet.png'}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
