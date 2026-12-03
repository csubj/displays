# Ulanzi TC001 / TC002 with Awtrix NG

The stock Ulanzi firmware is app-only and has no local API, so the panel is
reflashed once with [Awtrix NG](https://github.com/Blueforcer/awtrix-ng) custom
firmware — the successor to Awtrix 3, rewritten from scratch. Its documentation
is at <https://blueforcer.github.io/awtrix-ng/>. Awtrix NG serves an HTTP API on
port 80 (`/api/v1/...`) with no authentication by default.

## Flashing and pairing

1. Flash Awtrix NG: a TC001 or a DIY ESP32/ESP32-S3 from the browser flasher
   (<https://blueforcer.github.io/awtrix-ng/getting-started/flashing/>), a TC002
   with the USB installer
   (<https://blueforcer.github.io/awtrix-ng/tc002/getting-started/tc002/>). The
   installer sets the WiFi credentials too.
2. On first boot a TC001/DIY panel raises its own WiFi access point; connect to
   it and set your WiFi credentials plus a **static IP or DHCP reservation**.
3. Confirm the panel answers:

   ```bash
   curl -sS http://<ip>/api/v1/device
   ```

   The device also announces itself as `awtrixng-<last six MAC characters>.local`,
   but mDNS names cannot be matched by a Kubernetes NetworkPolicy, so keep the
   numeric address in the config.
4. Reserve that address on your router, same as the Pixoo.

## Behaviour worth knowing

- **No raw-pixel API.** Awtrix NG renders text, icons, charts and a `draw`
  command list, so animation means a pushed app (`PUT
  /api/v1/apps/pushed/<name>`) whose icon is an animated GIF — a TC002 also
  accepts a GIF/JPEG/PNG URL or data URL — or `draw` commands the firmware
  re-renders. That is the shape the Awtrix `Framer` implementation should take.
- **Global uppercase setting.** Awtrix NG can force uppercase globally. The
  driver sends `textCase: "asTyped"` so text shows exactly as sent, whatever the
  panel's global setting is.
- **Strict validation.** An unknown key or enum value rejects the whole request
  with `422`, so the driver only sends keys the Awtrix schema documents.
- **Notification queue.** It holds 32 messages; with `stack: false` (the
  default here) a message replaces the one on screen instead of queueing behind
  it.
- **`clear` is a dismissal**, not a blank: `DELETE /api/v1/notifications/active`
  drops the message and the clock falls back to its app rotation.
- **No frame or GIF-URL support yet.** `POST /frames` and `POST /gif` return
  `501` for this driver until the pushed-app path is implemented.
