"""Output writers for pixelframes: PNG previews, animated GIF, panel payload.

Everything here is standard library only. The GIF writer builds its palette from
the colours the scene actually used, so scenes do not have to declare one.
"""

from __future__ import annotations

import base64
import json
import struct
import urllib.error
import urllib.request
import zlib
from pathlib import Path


# --------------------------------------------------------------------- PNG ----
def write_png(path, pixels: bytes, width: int, height: int, scale: int = 1) -> None:
    """Write raw RGB24 pixels as a PNG, optionally nearest-neighbour upscaled."""
    rows = []
    for y in range(height):
        line = bytearray([0])
        for x in range(width):
            i = (y * width + x) * 3
            px = bytes(pixels[i:i + 3])
            for _ in range(scale):
                line += px
        for _ in range(scale):
            rows.append(bytes(line))
    raw = b"".join(rows)
    ihdr = struct.pack(">IIBBBBB", width * scale, height * scale, 8, 2, 0, 0, 0)
    chunks = b""
    for tag, data in ((b"IHDR", ihdr), (b"IDAT", zlib.compress(raw, 9)), (b"IEND", b"")):
        chunks += struct.pack(">I", len(data)) + tag + data
        chunks += struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
    Path(path).write_bytes(b"\x89PNG\r\n\x1a\n" + chunks)


# --------------------------------------------------------------------- GIF ----
def build_palette(frames: list[bytes], width: int, height: int):
    """Map every colour in the frames onto a 256-entry palette.

    The palette is the most-used colours in the animation (flat fills, sky,
    water) so the dominant areas stay exact; rarer shades, mostly blend colours
    on edges, are mapped to the nearest entry.
    """
    counts: dict[tuple[int, int, int], int] = {}
    for f in frames:
        for i in range(0, width * height * 3, 3):
            key = (f[i], f[i + 1], f[i + 2])
            counts[key] = counts.get(key, 0) + 1
    ranked = sorted(counts.items(), key=lambda kv: (-kv[1], kv[0]))
    palette = [c for c, _ in ranked[:256]]
    if len(palette) < 256:
        palette += [(0, 0, 0)] * (256 - len(palette))
    lookup = {}
    for color in counts:
        if color in palette:
            lookup[color] = palette.index(color)
            continue
        best, bestd = 0, 1 << 30
        for j, p in enumerate(palette):
            d = (p[0] - color[0]) ** 2 + (p[1] - color[1]) ** 2 + (p[2] - color[2]) ** 2
            if d < bestd:
                best, bestd = j, d
        lookup[color] = best
    return palette, lookup


def _lzw(data: bytes) -> bytes:
    """GIF LZW, fixed 9-bit codes.

    The encoder runs one dictionary entry ahead of any decoder, so a code-size
    increase at the 512-entry boundary is where hand-rolled GIF encoders
    desynchronise. Rather than track that offset, this encoder resets the
    dictionary (emits a clear code) as soon as it would need entry 512, which
    keeps every code at 9 bits and stays valid for any decoder.
    """
    clear, end = 256, 257
    limit = 400  # reset well before any decoder widens past 9 bits
    table = {bytes([i]): i for i in range(256)}
    next_code = 258
    codes = [clear]
    cur = b""
    for byte in data:
        nxt = cur + bytes([byte])
        if nxt in table:
            cur = nxt
            continue
        codes.append(table[cur])
        if next_code < limit:
            table[nxt] = next_code
            next_code += 1
        else:
            codes.append(clear)
            table = {bytes([i]): i for i in range(256)}
            next_code = 258
        cur = bytes([byte])
    if cur:
        codes.append(table[cur])
    codes.append(end)

    bits = bytearray()
    acc, nbits = 0, 0
    for code in codes:
        acc |= code << nbits
        nbits += 9
        while nbits >= 8:
            bits.append(acc & 0xFF)
            acc >>= 8
            nbits -= 8
    if nbits:
        bits.append(acc & 0xFF)

    out = bytearray([8])  # LZW minimum code size, leading the image data block
    for i in range(0, len(bits), 255):
        chunk = bits[i:i + 255]
        out.append(len(chunk))
        out += chunk
    out.append(0)
    return bytes(out)


def write_gif(path, frames: list[bytes], width: int, height: int, delay_ms: int = 90) -> None:
    """Write a looping animated GIF from raw RGB24 frames."""
    palette, lookup = build_palette(frames, width, height)
    delay_cs = max(1, round(delay_ms / 10))  # GIF delays are hundredths of a second
    out = bytearray(b"GIF89a")
    out += struct.pack("<HHBBB", width, height, 0xF7, 0, 0)
    for p in palette[:256]:
        out += bytes(p)
    # NETSCAPE2.0 loop extension: 0 = loop forever
    out += b"\x21\xFF\x0BNETSCAPE2.0\x03\x01\x00\x00\x00"
    for f in frames:
        idx = bytearray(width * height)
        for i in range(width * height):
            idx[i] = lookup[(f[i * 3], f[i * 3 + 1], f[i * 3 + 2])]
        out += b"\x21\xF9\x04\x04" + struct.pack("<H", delay_cs) + b"\x00\x00"
        out += b"\x2C" + struct.pack("<HHHHB", 0, 0, width, height, 0)
        out += _lzw(bytes(idx))
    out += b"\x3B"
    Path(path).write_bytes(bytes(out))


# ----------------------------------------------------------------- payload ----
def build_payload(frames: list[bytes], delay_ms: int) -> dict:
    """The body for POST /v1/devices/{name}/frames."""
    return {
        "frames": [base64.b64encode(f).decode() for f in frames],
        "frame_delay_ms": delay_ms,
    }


def write_payload(path, frames: list[bytes], delay_ms: int) -> None:
    Path(path).write_text(json.dumps(build_payload(frames, delay_ms)))


def upload(url: str, frames: list[bytes], delay_ms: int, token: str | None = None) -> dict:
    """POST the animation to a running displayd instance and return its reply."""
    body = json.dumps(build_payload(frames, delay_ms)).encode()
    req = urllib.request.Request(url, data=body, method="POST")
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", f"Bearer {token}")
    try:
        with urllib.request.urlopen(req, timeout=180) as resp:
            return json.loads(resp.read().decode())
    except urllib.error.HTTPError as exc:
        raise RuntimeError(f"{url} rejected the upload: {exc.code} {exc.read().decode()!r}") from exc
