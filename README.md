# displays

Control plane for the house's pixel panels: a **Divoom Pixoo-64** and an
**Ulanzi TC002**. It runs in the k3s cluster defined in
[`hcf-infra`](../hcf-infra) and exposes a small JSON API that other services
call to put text on a panel. Animation upload is supported for panels that
accept pixel frames.

The panels themselves are dumb LAN devices. Everything smart — which message
to show, when, in response to which event — belongs to the callers (a
scheduler, Home Assistant automations, a webhook from the doorbell), not here.
This service is the single writer that owns the (fragile) connection to each
panel.

## Status

- Text: implemented for both panels.
- Animation frames: implemented for the Pixoo-64. Awtrix frames are not wired
  up yet (the TC002 driver returns `501`).
- Scheduling / event sources: not yet. Callers drive the API.

## Hardware and pairing

### Divoom Pixoo-64

1. Install the official Divoom app and pair the panel over Bluetooth.
2. Add the device to your 2.4 GHz WiFi network from the app. The panel only
   joins 2.4 GHz.
3. The app shows the panel's IP under device info; you can also find it in the
   UDM Pro client list.
4. Give it a **DHCP reservation** on the UDM Pro (Client Devices → device →
   Settings → Fixed IP Address). Every cluster manifest refers to this address.
5. The panel answers the vendor's local HTTP API on port 80 (`POST /post` with
   a JSON `Command` envelope). No account, cloud round-trip or token is needed
   for text, brightness or frame upload.
6. Content pushed this way only renders on the panel's **custom channel**
   (index 3); the driver selects it before every write. If someone swipes the
   panel to a clock face, the next write brings the custom channel back.

Divoom's cloud endpoint `Device/ReturnSameLANDevice` is the only discovery
mechanism the vendor exposes, and it matches on the *caller's* public IP. A pod
egressing through a different NAT than the phone used at pairing time gets an
empty list even though the panel is reachable — another reason to pin the
address rather than discover it.

### Ulanzi TC002

The stock Ulanzi firmware is app-only and has no local API, so the panel is
reflashed once with [Awtrix 3](https://github.com/Blueforcer/awtrix3) custom
firmware. Awtrix 3 serves an HTTP API on port 80 with no authentication:

1. Flash Awtrix 3 over USB (the project's web flasher or `esptool`).
2. On first boot the panel raises its own WiFi access point; connect to it and
   set your WiFi credentials plus a **static IP or DHCP reservation**.
3. Confirm the panel answers: `curl http://<ip>/api/stats`.
4. Reserve that address on the UDM Pro, same as the Pixoo.

Because both panels listen on plain HTTP with no auth, they are LAN-only
devices. Do not expose them to the internet; the cluster service is the only
thing that should talk to them.

## Network path from the cluster

```
caller (pod / LAN client)
  -> displays.hcf (Traefik ingress, 10.0.0.200)
  -> displays Service (namespace displays)
  -> displayd pod
  -> http://10.0.0.61:80 (Pixoo-64, DHCP reservation)
  -> http://10.0.0.62:80 (TC002, DHCP reservation)
```

- The pods reach the panels over the `10.0.0.0/24` LAN the same way the nodes
  do; no host networking, port-forward or extra route is needed.
- `deploy/k8s/networkpolicy.yaml` fences the pod to exactly those two IPs on
  port 80 plus DNS. If a reservation moves, update the policy **and** the
  ConfigMap — otherwise calls fail with `503`.
- Device addresses are pinned in `deploy/k8s/configmap.yaml`. NetworkPolicy
  cannot match a DNS name, so hostnames are only useful if you also forward
  CoreDNS to the UDM Pro resolver.
- Traffic to the panels stays plain HTTP. TLS terminates at Traefik on the
  ingress side; the device hop is inside the LAN.

## API

All routes are under `/v1` and address a panel by the name in the config file.
When `DISPLAYS_API_TOKEN` is set, every `/v1` call needs
`Authorization: Bearer <token>`; `/healthz` stays open for probes.

| Method | Path                              | Purpose                            |
| ------ | --------------------------------- | ---------------------------------- |
| GET    | `/healthz`                        | Liveness/readiness                 |
| GET    | `/v1/devices`                     | List panels; `?probe=1` checks them |
| GET    | `/v1/devices/{name}`              | Probe one panel                    |
| POST   | `/v1/devices/{name}/text`         | Draw or scroll text                |
| POST   | `/v1/devices/{name}/clear`        | Blank the panel                    |
| POST   | `/v1/devices/{name}/brightness`   | Set backlight 0-100                |
| POST   | `/v1/devices/{name}/frames`       | Upload an animation (Pixoo only)   |

### Text

```bash
curl -sS -X POST http://displays.hcf/v1/devices/pixoo-64/text \
  -H 'Authorization: Bearer <token>' \
  -d '{"text":"Bin night","color":"#00FF00","align":"center","scroll":false}'
```

Fields: `text` (required, ≤512 chars), `color` (`#RRGGBB`), `font`, `speed`
(0-200, percent of the panel's own default scroll speed; 100 is default),
`align` (`left`/`center`/`right`), `scroll`, `duration_seconds`, `repeat`,
`stack`, `wakeup`, `icon`. Unknown fields are rejected so typos fail loudly.
`stack`, `wakeup` and `icon` only apply to the Awtrix panel.

Panel quirks the driver hides, but that callers should know about:

- The Pixoo has no static text overlay: `Draw/SendHttpText` always scrolls
  left, so `scroll:false` only documents intent. Anything longer than 64 px
  keeps scrolling until it has passed.
- The Pixoo ignores text while it is showing a clock face; the driver selects
  the custom channel first, which is what makes the text appear.
- Awtrix uppercases text by default through a global panel setting. The driver
  sends `textCase: 2` so text shows exactly as sent, whatever the panel's
  global setting is.

Response codes: `200` displayed, `400` bad request, `401` bad token, `404`
unknown device, `501` operation unsupported by that panel, `503` panel
unreachable, `502` panel rejected the command.

### Frames (animation)

```bash
# one frame: raw RGB24, 64*64*3 bytes, base64 encoded
curl -sS -X POST http://displays.hcf/v1/devices/pixoo-64/frames \
  -H 'Authorization: Bearer <token>' \
  -d '{"frames":["<base64 rgb24>"],"frame_delay_ms":100}'
```

Each frame must be `width*height*3` bytes of row-major RGB24 for the panel in
the config (64x64 for the Pixoo-64). The Pixoo firmware tolerates at most **40
frames** per upload; the driver rejects more rather than letting the panel
crash. The Pixoo also stops answering after roughly 300 updates, which is why
every write resets its buffer first.

## Local development

```bash
go test ./...
DISPLAYS_CONFIG=config.example.json go run ./cmd/displayd -listen :8080
curl -sS localhost:8080/v1/devices?probe=1
```

`config.example.json` uses the placeholder reservations `10.0.0.61` /
`10.0.0.62`; edit it to match yours.

## Deploy

```bash
# once
kubectl -n displays create secret generic displays-api \
  --from-literal=token="$(openssl rand -hex 24)"

kubectl apply -k deploy/k8s
```

Then add the UDM Pro DNS records (`displays.hcf` and
`*.hcf.haltcatchfire.io` → `10.0.0.200`) as described in
[`hcf-infra/docs/unifi-router-changes.md`](../hcf-infra/docs/unifi-router-changes.md).
From inside the cluster, callers can skip the ingress and use
`http://displays.displays.svc.cluster.local`.

Verify:

```bash
kubectl -n displays get pods,svc,ingress
kubectl -n displays exec deploy/displays -- \
  /usr/local/bin/displayd -h   # or just curl the health endpoint
curl -sS http://displays.hcf/healthz
curl -sS http://displays.hcf/v1/devices?probe=1 -H 'Authorization: Bearer <token>'
```

If `probe=1` reports a panel offline, check the DHCP reservation first, then
the NetworkPolicy IP. The probe is a read-only command on each panel
(`Channel/GetIndex` for the Pixoo, `GET /api/stats` for Awtrix), so it also
proves the IP still points at the right kind of device.

## Device behaviour worth knowing before you build on this

- **Pixoo writes are paced.** The panel's renderer is single-threaded and drops
  bursts without an error, and has been observed to freeze after roughly 300
  consecutive pushes. The driver keeps at least 200 ms between commands and
  resets the drawing buffer before each write. A 40-frame animation therefore
  takes ~8 s to upload.
- **Animations have two paths.** Frame-by-frame `Draw/SendHttpGif` (what this
  service does, ≤40 frames) or `Device/PlayTFGif` with `FileType: 2`, which
  hands the panel a URL to download and loop — no frame ceiling, but it returns
  `error_code: 0` even when the download fails, so it needs an out-of-band
  check. Not wired up here yet.
- **Awtrix has no raw-pixel API.** Animation on the TC002 means `/api/custom`
  apps (persistent, re-rendering) or uploading an 8×8 GIF icon to the device's
  icon folder. That is the shape the Awtrix `Framer` implementation should take.
- **Neither panel speaks TLS**, so the device hop stays plain HTTP inside the
  LAN and the ingress is the only TLS boundary.

Research notes with per-claim source links, including the conflicts between
sources and which one this implementation followed, are in
[`docs/research/display-devices-apis.md`](docs/research/display-devices-apis.md).

## Layout

```
cmd/displayd/          service entrypoint
internal/device/       device model + interface
internal/device/pixoo/ Divoom Pixoo local API driver
internal/device/awtrix/Ulanzi TC002 (Awtrix 3) driver
internal/httpapi/      HTTP API
internal/registry/     config -> drivers
deploy/k8s/            namespace, config, deployment, service, ingress, netpol
```

## Roadmap

1. **Animation** — finish Awtrix frame support (Awtrix renders text/icons and a
   `draw` instruction list rather than raw frames; map `device.Frame` onto that)
   and add a `POST /v1/devices/{name}/gif` that accepts a GIF and slices it.
2. **Scenes / presets** — named layouts composed by the service, so callers ask
   for `weather` instead of pixel geometry.
3. **Event sources** — an in-service scheduler (time of day, sunrise/sunset) and
   a small set of webhooks, so the panels work without an external caller.
4. **State** — remember the last message per panel so a pod restart repaints
   instead of going blank.
