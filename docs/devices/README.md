# Devices

Per-panel setup and behaviour notes for the hardware `displayd` drives. The
service is the only thing that should talk to these panels: they are LAN-only
devices, and the notes here explain why.

- [Divoom Pixoo-64](pixoo-64.md) — vendor firmware, local HTTP API on the
  custom channel.
- [Ulanzi TC001/TC002 with Awtrix NG](awtrix-tc002.md) — reflashed panel,
  `/api/v1/...` HTTP API.

## Shared constraints

- **No authentication on the device side.** Both panels answer plain HTTP with
  no token, so they belong on a trusted LAN. Do not expose them to the
  internet; the cluster service is the only client they should see.
- **No TLS.** The device hop stays plain HTTP inside the LAN. TLS terminates at
  the ingress, which is the only TLS boundary in the path.
- **Single writer.** Both panels are write-only: they report "accepted", not
  "displayed", and they drop bursts without an error. That is why `displayd`
  paces writes, resets buffers, and keeps one process as the owner of each
  device.
- **Pin the address.** Discovery is weak on both vendors (Divoom matches on the
  caller's public IP, Awtrix announces mDNS names that a NetworkPolicy cannot
  match), so every deployment uses a static IP or DHCP reservation.

Research notes with per-claim source links, including the conflicts between
sources and which one this implementation followed, are in
[`../research/display-devices-apis.md`](../research/display-devices-apis.md).

For how the cluster reaches these addresses (Service, ingress, NetworkPolicy),
see [`../networking.md`](../networking.md).
