# Documentation

- [`devices/`](devices/) — per-panel setup, pairing and behaviour notes for the
  Divoom Pixoo-64 and Ulanzi TC001/TC002 running Awtrix NG, plus the constraints
  they share (no auth, no TLS, single writer, pinned addresses).
- [`networking.md`](networking.md) — how the cluster reaches the panels:
  ingress, Service, NetworkPolicy, and where TLS stops.
- [`research/display-devices-apis.md`](research/display-devices-apis.md) —
  source-linked research on both vendor APIs, including the conflicts between
  sources and which one this implementation followed.

The service API, animation assets, deployment and release process are documented
in the [README](../README.md).
