#!/usr/bin/env python3
"""pixelframes — render looping pixel-art animations for the Pixoo-64.

Examples
--------
    # render the built-in ferry animation into ./out
    python3 tools/pixelframes/pixelframes.py --scene seattle-ferry --out out

    # same, and push it to a running displayd on the panel's LAN
    python3 tools/pixelframes/pixelframes.py --scene seattle-ferry --out out \\
        --upload http://10.0.0.61:8080/v1/devices/pixoo-64/frames

    # list the scenes this tree knows about
    python3 tools/pixelframes/pixelframes.py --list-scenes

Outputs per scene: a looping GIF (the reusable asset), the JSON body for
POST /v1/devices/{name}/frames, and optional upscaled PNG previews for review.
Pure standard library — no Pillow, no numpy.
"""

from __future__ import annotations

import argparse
import os
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import animation  # noqa: E402
import output  # noqa: E402
from scenes import get_scene, list_scenes  # noqa: E402


def parse_size(text: str) -> tuple[int, int]:
    try:
        w, h = text.lower().split("x", 1)
        width, height = int(w), int(h)
    except ValueError:
        raise argparse.ArgumentTypeError("size must look like 64x64") from None
    if width < 1 or height < 1:
        raise argparse.ArgumentTypeError("size must be positive")
    return width, height


def parse_frames(text: str) -> list[int]:
    try:
        return sorted({int(part) for part in text.split(",") if part.strip()})
    except ValueError:
        raise argparse.ArgumentTypeError("preview frames must be comma-separated integers") from None


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(
        description="Render looping pixel-art animations for a Divoom Pixoo-64.",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=__doc__,
    )
    p.add_argument("--scene", help="scene name (see --list-scenes)")
    p.add_argument("--list-scenes", action="store_true", help="print available scenes and exit")
    p.add_argument("--frames", type=int,
                   help=f"frame count, 1-{animation.MAX_FRAMES} (default: the scene's)")
    p.add_argument("--delay-ms", type=int,
                   help="per-frame delay in ms (default: the scene's; displayd clamps to 1000)")
    p.add_argument("--size", type=parse_size, default=None,
                   help="panel size as WxH (default: the scene's native size)")
    p.add_argument("--out", type=Path, help="output directory (created if missing)")
    p.add_argument("--gif", help="GIF file name inside --out (default: <scene>.gif)")
    p.add_argument("--no-gif", action="store_true", help="skip the GIF asset")
    p.add_argument("--payload", help="payload file name inside --out (default: <scene>.frames.json)")
    p.add_argument("--no-payload", action="store_true", help="skip the JSON payload")
    p.add_argument("--preview", type=parse_frames, default=None,
                   help="comma-separated frame numbers to write as PNG (default: 0)")
    p.add_argument("--preview-scale", type=int, default=6,
                   help="nearest-neighbour upscale for previews (default: 6)")
    p.add_argument("--upload", metavar="URL",
                   help="POST the animation to this displayd frames endpoint")
    p.add_argument("--token", help="bearer token for --upload (or set DISPLAYS_API_TOKEN)")
    return p


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)

    if args.list_scenes:
        for cls in list_scenes():
            w, h = cls.native_size
            print(f"{cls.name:20s} {w}x{h}  {cls.description}")
        return 0

    if not args.scene:
        print("pixelframes: --scene is required (use --list-scenes to see the options)", file=sys.stderr)
        return 2
    if not args.out:
        print("pixelframes: --out is required", file=sys.stderr)
        return 2

    try:
        scene = get_scene(args.scene)
    except ValueError as exc:
        print(f"pixelframes: {exc}", file=sys.stderr)
        return 2

    width, height = args.size or scene.native_size
    frames_total = args.frames or scene.default_frames
    delay_ms = args.delay_ms or scene.default_delay_ms

    try:
        frames = animation.render_frames(scene, frames_total, width, height)
    except ValueError as exc:
        print(f"pixelframes: {exc}", file=sys.stderr)
        return 2

    if delay_ms > 1000:
        print(f"pixelframes: delay clamped by displayd to 1000 ms (asked for {delay_ms})", file=sys.stderr)

    args.out.mkdir(parents=True, exist_ok=True)
    written = []

    if not args.no_gif:
        gif_path = args.out / (args.gif or f"{scene.name}.gif")
        output.write_gif(gif_path, frames, width, height, delay_ms)
        written.append(gif_path)

    if not args.no_payload:
        payload_path = args.out / (args.payload or f"{scene.name}.frames.json")
        output.write_payload(payload_path, frames, delay_ms)
        written.append(payload_path)

    for frame_no in (args.preview if args.preview is not None else [0]):
        if not 0 <= frame_no < len(frames):
            print(f"pixelframes: preview frame {frame_no} is outside 0-{len(frames) - 1}", file=sys.stderr)
            continue
        preview_path = args.out / f"{scene.name}-f{frame_no:03d}.png"
        output.write_png(preview_path, frames[frame_no], width, height, scale=args.preview_scale)
        written.append(preview_path)

    for path in written:
        print(f"wrote {path} ({path.stat().st_size} bytes)")

    if args.upload:
        token = args.token or os.environ.get("DISPLAYS_API_TOKEN") or None
        reply = output.upload(args.upload, frames, delay_ms, token)
        print(f"uploaded {len(frames)} frames: {reply}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
