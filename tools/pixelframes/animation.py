"""Scene model and frame rendering for the pixelframes tool.

A scene is a class that knows how to draw one frame of a looping animation into
a Canvas. The tool renders a whole loop, writes a GIF and the JSON payload the
displayd `/frames` endpoint accepts.

Scene contract
--------------
Subclass `Scene` and set:

    name             registry key used by --scene
    description      one line shown by --list-scenes
    native_size      (width, height) the scene is drawn for
    default_frames   frame count used when --frames is omitted
    default_delay_ms per-frame delay used when --delay-ms is omitted

and implement `render(canvas, t, frame)` where `t = frame / total` runs from 0
up to (but not including) 1.

Loop seam: the panel restarts the animation from frame 0, so anything that
scrolls must complete a whole number of passes per loop. Use `loop_scroll` and
`loop_phase` from canvas.py rather than a free-running clock; those helpers
return to their starting position exactly at t = 1.
"""

from __future__ import annotations

from canvas import Canvas

MAX_FRAMES = 40  # Divoom Pixoo firmware tolerance; displayd enforces the same


class Scene:
    name = ""
    description = ""
    native_size = (64, 64)
    default_frames = MAX_FRAMES
    default_delay_ms = 90

    def render(self, canvas: Canvas, t: float, frame: int) -> None:
        raise NotImplementedError

    def validate(self, width: int, height: int) -> None:
        if (width, height) != tuple(self.native_size):
            raise ValueError(
                f"scene {self.name!r} draws at {self.native_size[0]}x{self.native_size[1]}, "
                f"not {width}x{height}")


def render_frames(scene: Scene, total: int, width: int, height: int) -> list[bytes]:
    """Render `total` frames of `scene` as raw RGB24 buffers."""
    if total < 1:
        raise ValueError("frame count must be at least 1")
    if total > MAX_FRAMES:
        raise ValueError(f"at most {MAX_FRAMES} frames per animation for this panel")
    scene.validate(width, height)
    canvas = Canvas(width, height)
    frames = []
    for frame in range(total):
        canvas.clear()
        scene.render(canvas, frame / total, frame)
        frames.append(canvas.rgb24())
    return frames
