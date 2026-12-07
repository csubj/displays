# Documentation

- [`devices/`](devices/) — per-panel setup, pairing and behaviour notes for the
  Divoom Pixoo-64 and Ulanzi TC001/TC002 running Awtrix NG, plus the constraints
  they share (no auth, no TLS, single writer, pinned addresses).
- [`networking.md`](networking.md) — how the cluster reaches the panels:
  ingress, Service, NetworkPolicy, and where TLS stops.
- [`research/display-devices-apis.md`](research/display-devices-apis.md) —
  source-linked research on both vendor APIs, including the conflicts between
  sources and which one this implementation followed.
- [`research/pixoo-64-advanced-capabilities.md`](research/pixoo-64-advanced-capabilities.md) —
  the full Pixoo-64 LAN command catalogue beyond GIF playback (positioned
  overlays, live clock and weather fields, URL-pulled text, clock faces, tools,
  buzzer, batching), firmware quirks, and feature ideas for `displayd`.

The service API, animation assets, deployment and release process are documented
in the [README](../README.md).
