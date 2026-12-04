"""Built-in scene registry for the pixelframes tool.

A scene module registers itself by decorating its class with `register`:

    from scenes import register
    from animation import Scene

    @register
    class MyScene(Scene):
        name = "my-scene"
        description = "what it shows"
        native_size = (64, 64)

        def render(self, canvas, t, frame):
            ...

Then `pixelframes.py --scene my-scene` can render it.
"""

from __future__ import annotations

from animation import Scene

SCENES: dict[str, type[Scene]] = {}


def register(cls: type[Scene]) -> type[Scene]:
    if not cls.name:
        raise ValueError(f"{cls.__name__} needs a scene name")
    if cls.name in SCENES:
        raise ValueError(f"duplicate scene name {cls.name!r}")
    SCENES[cls.name] = cls
    return cls


def get_scene(name: str) -> Scene:
    try:
        cls = SCENES[name]
    except KeyError:
        known = ", ".join(sorted(SCENES)) or "none"
        raise ValueError(f"unknown scene {name!r} (known: {known})") from None
    return cls()


def list_scenes() -> list[type[Scene]]:
    return [SCENES[name] for name in sorted(SCENES)]


# Import built-in scenes so their decorators run.
from scenes import bus, ferry, ferry_34  # noqa: E402,F401
