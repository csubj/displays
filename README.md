# displays

[![CI](https://github.com/csubj/displays/actions/workflows/ci.yml/badge.svg)](https://github.com/csubj/displays/actions/workflows/ci.yml)
[![Release](https://github.com/csubj/displays/actions/workflows/release.yml/badge.svg)](https://github.com/csubj/displays/actions/workflows/release.yml)
[![Latest release](https://img.shields.io/github/v/release/csubj/displays?sort=semver)](https://github.com/csubj/displays/releases/latest)
[![Go](https://img.shields.io/badge/go-1.24%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Go Reference](https://pkg.go.dev/badge/github.com/csubj/displays.svg)](https://pkg.go.dev/github.com/csubj/displays)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)
[![Container image](https://img.shields.io/badge/ghcr.io-displays-2496ED?logo=docker&logoColor=white)](https://github.com/csubj/displays/pkgs/container/displays)
[![Helm chart](https://img.shields.io/badge/helm-charts%2Fdisplays-0F1689?logo=helm&logoColor=white)](https://github.com/csubj/displays/pkgs/container/charts%2Fdisplays)

`displayd` is a small HTTP control plane for LAN pixel panels. It takes a set
of dumb, vendor-specific devices and puts one addressable API in front of them:
callers name a panel, and the service selects the right driver, payload and
write pacing for the hardware behind that name.

It drives **Divoom Pixoo** panels (vendor local HTTP API, custom channel) and
**Ulanzi TC001/TC002** panels running **Awtrix NG** custom firmware. Both
answer plain HTTP on the LAN with no auth and no cloud dependency, both have
their own payload quirks, and both drop bursts without reporting an error — the
kind of fragile thing a single-writer service should own on the caller's behalf.

The panels themselves are dumb. Everything smart — which message to show, when,
in response to which event — belongs to the callers (a scheduler, Home
Assistant automations, a webhook from the doorbell), not here. This service is
the single writer that owns the connection to each panel.

## Features and capabilities

| Capability | What it provides |
| ---------- | ---------------- |
| Multi-panel registry | Panels are named devices in `config.json`; each name maps to a driver, so one binary serves mixed hardware and callers never see vendor specifics. |
| Text | Static or scrolling text with color, font, speed, alignment, duration, repeat, icon, wakeup and stack options, translated per driver. |
| Clear and brightness | Dismiss the current message or blank the panel; set backlight 0-100. |
| Animation upload | Raw RGB24 frames base64-encoded, paced, keyed by the id the panel hands out, with the panel's frame ceiling enforced before sending. |
| GIF by URL | Hand the panel a URL it downloads and loops itself — a real animation without the frame ceiling or upload pacing. |
| QR codes | Wi-Fi join codes, URLs and arbitrary text, contacts, phone numbers, SMS and email drafts, and map pins, rasterised to the panel's matrix. |
| Probes | Read-only per-panel health checks (`?probe=1`) that prove the address still points at the expected device kind. |
| Weather idle loop | Optional background loop that reads Open-Meteo (no API key), maps the reading to a bundled animation and repaints the panel, backing off after any API write. |
| Brightness schedule | Optional chart-rendered CronJobs dim one panel at night and restore it in the morning — configurable times, percentages and time zone — as clients of the brightness API; displayd itself stays scheduler-free. |
| Animation asset set | Embedded manifest plus GIFs; a Go package turns a forecast reading into the loop to show, and never hard-codes file names. |
| Frame generator | Dependency-free Python tool that renders scenes, looping GIFs and the exact JSON body the frames endpoint accepts. |
| Auth | Optional bearer token on every `/v1` route; `/healthz` stays open for probes. |
| Deployment | Helm chart that renders ConfigMap, Deployment, Service, optional Ingress, optional brightness-schedule CronJobs and a NetworkPolicy fenced to the configured panel IPs; image and chart published to GHCR on a tag. |

### Supported panels

| Panel | Text | Clear | Brightness | Frames | GIF URL | QR |
| ----- | ---- | ----- | ---------- | ------ | ------- | -- |
| Divoom Pixoo-64 (vendor firmware) | yes | yes | yes | yes (≤40 frames) | yes | yes |
| Ulanzi TC002 / TC001 with Awtrix NG | yes | yes (dismiss) | yes | `501` | `501` | `501` |

Anything else is a driver away: the registry is a small interface, and the
HTTP layer already reports `501` for operations a panel cannot do.

## Status

- Text: implemented for both panels.
- Animation: implemented for the Pixoo-64 over both paths — uploaded frames and
  a GIF URL the panel fetches and loops itself. Awtrix frames are not wired up
  yet (the TC002 driver returns `501` for both).
- QR codes: implemented for the Pixoo-64 through the frame path. The panel has
  no QR command; the symbol is rasterised here and uploaded as a frame.
- Scheduling / event sources: displayd itself has none — callers drive the API,
  apart from the optional weather idle loop. The chart can render
  brightness-schedule CronJobs (night dimming) as API clients.

## Documentation

- [`docs/devices/`](docs/devices/) — pairing, static-IP setup and behaviour
  notes for each panel family, plus the constraints they share: no auth on the
  device side, no TLS, one writer, pinned addresses.
- [`docs/networking.md`](docs/networking.md) — how the cluster reaches the
  panels (ingress, Service, NetworkPolicy) and where TLS stops.
- [`docs/research/display-devices-apis.md`](docs/research/display-devices-apis.md)
  — source-linked research on both vendor APIs, including the conflicts between
  sources and which one this implementation followed.

The rest of this README covers the service itself: the API, animation assets,
the weather loop, deployment and release.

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
| POST   | `/v1/devices/{name}/clear`        | Dismiss the message / blank the panel |
| POST   | `/v1/devices/{name}/brightness`   | Set backlight 0-100                |
| POST   | `/v1/devices/{name}/frames`       | Upload an animation (Pixoo only)   |
| POST   | `/v1/devices/{name}/gif`          | Play a GIF the panel fetches (Pixoo only) |
| POST   | `/v1/devices/{name}/qr`           | Draw a QR symbol (Pixoo only)      |

### Text

```bash
curl -sS -X POST http://displays.hcf/v1/devices/pixoo-64/text \
  -H 'Authorization: Bearer <token>' \
  -d '{"text":"Bin night","color":"#00FF00","align":"center","scroll":false}'
```

Fields: `text` (required, ≤512 chars), `color` (`#RRGGBB`), `font`, `speed`
(0-200, percent of the panel's own default scroll speed; 100 is default),
`align` (`left`/`center`/`right`), `scroll`, `duration_seconds`, `repeat`,
`stack`, `wakeup`, `icon`. `duration_seconds` also holds the weather idle loop
off the panel for that long. Unknown fields are rejected so typos fail loudly.
`stack`, `wakeup` and `icon` only apply to the Awtrix panel.

Per-device quirks that the driver hides but callers should know about —
Pixoo scrolling and clock faces, Awtrix `textCase`, strict validation and its
notification queue, and what `clear` means on each panel — are documented in
[`docs/devices/`](docs/devices/).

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

The upload is keyed by an id the panel hands out, so the driver reads it with
`Draw/GetHttpGifId` after resetting the buffer and sends every frame under that
id. This is not bookkeeping a caller can skip: `Draw/ResetHttpGifId` does not
roll the counter back, and an upload under a stale id is accepted
(`error_code: 0`) but leaves a single frozen frame on the panel. Frames of one
animation must also share the id — sending a fresh id per frame turns the upload
into a series of one-frame animations, which plays through once and stops
instead of looping.

### GIF by URL

```bash
curl -sS -X POST http://displays.hcf/v1/devices/pixoo-64/gif \
  -H 'Authorization: Bearer <token>' \
  -d '{"url":"http://10.0.0.5:8000/weather.gif"}'
```

`url` must be absolute http(s) and reachable **from the panel**, not from the
cluster: the panel downloads and loops the file itself. That is the advantage —
a real GIF, no 40-frame ceiling, no 8-second paced upload — and the catch: the
panel acknowledges `Device/PlayTFGif` before it fetches anything and answers
`error_code: 0` even when the URL is unreachable. A `200` from this endpoint
means "accepted", not "on screen". If you need proof, serve the file from a host
whose access log you can read and look for a request from the panel's address.

A pod cannot be the file host unless the panel can route to it, so in practice
the GIF lives on a LAN host (a NAS, Home Assistant's `/local`, or a small static
server next to the panels).

### QR codes

```bash
# a Wi-Fi join code for guests
curl -sS -X POST http://displays.hcf/v1/devices/pixoo-64/qr \
  -H 'Authorization: Bearer <token>' \
  -d '{"wifi":{"ssid":"HCF-Guest","password":"guestwifi2026"},"duration_seconds":3600}'

# a URL or any other text
curl -sS -X POST http://displays.hcf/v1/devices/pixoo-64/qr \
  -H 'Authorization: Bearer <token>' \
  -d '{"text":"https://example.com/guest"}'
```

Set exactly one payload field. Each renders to the payload format a phone
camera acts on, with the escaping and normalisation done here rather than left
to the caller:

| Field | Renders |
| ----- | ------- |
| `text` | The string as-is: a URL, a note, a phone number — whatever the scanner offers to open or search. |
| `wifi` | `WIFI:T:<auth>;S:<ssid>;P:<password>;;` — `ssid`, `password`, `auth` (`WPA` for WPA2/WPA3, `WEP`, `nopass`) and `hidden`. A phone joins the network without typing a password. |
| `contact` | A MECARD card — `name`, `org`, `tel`, `email`, `url`, `address`. |
| `tel` | `tel:` with the number reduced to digits and a leading `+`. |
| `sms` | `SMSTO:<number>:<message>`, a draft message. |
| `email` | A `mailto:` link with an optional `subject` and `body`. |
| `geo` | `geo:<lat>,<lon>`, with an optional `label` in the `?q=` query. |

`ecc` sets the error-correction level (`L`, `M`, `Q` or `H`; default `M`) and
`brightness` sets the backlight first, 0-100. The symbol stays until something
else writes to the panel; `duration_seconds` additionally holds the weather idle
loop off for that long, so it cannot repaint over a code guests are still
scanning.

**Size limit.** The panel is 64x64 and the symbol is drawn at one LED per
module, so the largest symbol that fits is QR version 9 (53x53 modules) plus the
spec's four-module quiet zone: 61x61 pixels. That caps a byte-mode payload at
230 bytes with `L`, 180 with `M`, 130 with `Q` and 98 with `H`. Anything longer
is a `400` with the size in the message.

**Why one LED per module.** Scaling a symbol up to two LEDs per module is worse
than it looks: the centre of an even-scaled module falls on the gap between the
LEDs, and the symbol stops decoding. Light modules are lit and dark modules are
off, because inverted symbols are rejected by ZXing-based scanners. Measured on
a simulated panel (LED dot spread, camera blur, ZXing decode), the rendering
decodes with margin at up to 0.4 module-widths of blur, at brightness 70-100 and
with unlit modules still glowing slightly.

### Ready-made animations

`assets/animations/seattle-ferry/` is a weather set: a Washington State Ferries
boat crossing Elliott Bay in front of the Seattle skyline, one 40-frame loop for
every weather condition, each in a day and a night variant:

```
assets/animations/seattle-ferry/
  manifest.json            condition -> {day, night} files, WMO codes, defaults
  <condition>-day.gif      clear, partly-cloudy, cloudy, fog, drizzle, rain,
  <condition>-night.gif    thunderstorm, snow, windy
  previews/                frame 0 of each variant (review only, not embedded)
  contact-sheet.png        every variant side by side (review only)
```

The service side reads the manifest, never hard-coded file names.
`assets.Animations` embeds every manifest and GIF, and `internal/animset` turns a
forecast reading into the loop to show:

```go
set, _ := animset.Load(assets.Animations, assets.SeattleFerry)
cond := set.Choose(wmoCode, windKPH)            // e.g. 63, 12 -> "rain"
frames, delayMS, _ := set.Frames(cond, animset.Night) // for device.Framer
gifBytes, _ := set.GIF(cond, animset.Day)       // to host for /gif
```

`Choose` maps a WMO weather code (Open-Meteo's `weather_code`) through the
manifest, falls back to `default_condition` for codes it does not know, and
switches to `windy` at `windy_kph` or above, but only over clear, partly cloudy
or cloudy skies, so wind never hides rain or fog.

`tools/pixelframes/` is the generator — a dependency-free Python tool that
renders raw frames for the panel, a looping GIF, and the exact JSON body the
frames endpoint takes:

```bash
make animations                                   # rebuild the whole ferry set
python3 tools/pixelframes/pixelframes.py --list-scenes
python3 tools/pixelframes/pixelframes.py --scene seattle-ferry-rain-night \
  --out out --upload http://<displayd>/v1/devices/pixoo-64/frames
```

It enforces the panel's 40-frame ceiling and keeps every scrolling element on a
whole number of passes per loop, so the animation does not jump when the panel
restarts it. Adding a scene is a small module in `tools/pixelframes/scenes/`; see
[`tools/pixelframes/README.md`](tools/pixelframes/README.md).

### Hosted playback

By default every animation the weather loop or a bus board shows is pushed to
the Pixoo frame by frame: about 9 s for 40 frames, with no picture while it
uploads. Set `public_base_url` to an address at which the **panel** can reach
displayd over plain http, and displayd hosts the animation instead and lets
the panel download and loop it:

```json
"public_base_url": "http://displays.hcf"
```

(Helm: `publicBaseURL`.) For each paint, displayd encodes the frames as a GIF
and serves it, unauthenticated and read-only, at
`GET /hosted/{device}/{key}.gif`. It then sends `Device/PlayTFGif` with a
one-time URL (`?n=<play>`). A paint counts as delivered only when displayd
sees the panel download that URL in full, because the panel acknowledges the
play command even when the download fails. If no download arrives within
10 s, the same frames are pushed as before, and hosting is retried after
10 minutes. The URL must be `http` (the Pixoo cannot download over TLS),
the ingress must serve it without an https redirect, and the panel's DNS
must resolve the host; see [`docs/networking.md`](docs/networking.md).

The GIF has one global palette and no transparency, and every frame after
the first is cropped to what changed. A board over 256 colours (the
rain-night and fog bus boards) has its closest colours merged, a few RGB
steps at most; anything that would need a bigger shift is pushed instead.

The idle and bus status report how the current picture got there:

```bash
curl -sS http://displays.hcf/v1/devices/pixoo-64/idle
# ..."delivery":"hosted"}
# or, after a fallback:
# ..."delivery":"push","fallback_reason":"fetch timeout",
#    "hosted_backoff_until":"2026-12-07T05:10:00Z"}
```

`GET /v1/devices/pixoo-64/bus` carries the same three fields.

### Weather idle loop

With a `weather_idle` block in the config, displayd keeps the seattle-ferry
loop matching the current weather on one panel:

```json
"weather_idle": {"device": "pixoo-64", "latitude": 47.6062, "longitude": -122.3321,
                 "interval_minutes": 15, "hold_minutes": 5,
                 "special_chance": 0.005, "special_minutes": 30, "holidays": true}
```

Every `interval_minutes` (default 15) it reads `weather_code` and
`wind_speed_10m` from Open-Meteo (no API key), picks the condition with
`Choose`, and uploads it. Day vs night comes from the actual sunrise and sunset
at the location (Open-Meteo `daily=sunrise,sunset`, yesterday through
tomorrow), and the loop also wakes 5 s after each sunrise and sunset, so the
panel flips on time instead of at the next check. If the API has not answered
yet, it uses Open-Meteo's `is_day`, and before any answer the local clock
(07:00-19:00). `GET /v1/devices/<name>/idle` shows `daylight` and
`next_sun_event`. It re-uploads only when the variant changes or something else drew
over it, and it stays off the panel for `hold_minutes` after any API write
(text, frames, gif, clear). The pod needs HTTPS egress, which the
NetworkPolicy allows to public addresses on 443.

#### Special conditions (explicit trigger only)

The ferry set also has eight trigger-only conditions. They carry
`"manual": true` and no WMO codes in `manifest.json`, so no forecast ever picks
them:

| condition | what happens |
|---|---|
| `meteors` | fireballs streak across the sky and splash into the bay |
| `lake-of-fire` | Elliott Bay is lava: bubbling, flames at the hull, embers rising |
| `ufo-attack` | a saucer tractor-beams a car and a cow off the deck, lasers the water |
| `kraken` | purple tentacles rise around the ferry in a storm; an eye blinks off the bow |
| `rubber-duck` | a giant rubber duck bobs behind the ferry |
| `rainier-eruption` | Mount Rainier erupts: ash plume, lava bombs, ashfall |
| `ghost-ferry` | the ferry is a flickering spectre, with little ghosts circling it |
| `frog-rain` | it rains frogs; a frog on the stack croaks |

Every one has a day and a night variant. A triggered special keeps following
the forecast's `is_day` on every tick, so one that runs past sunset switches to
its night loop.

```bash
# show one now, for 20 minutes (default 30, max 24h)
curl -sS -X POST $D/v1/devices/pixoo-64/idle/special \
  -d '{"condition":"ufo-attack","duration_minutes":20}'
curl -sS $D/v1/devices/pixoo-64/idle              # status + list of specials
curl -sS -X DELETE $D/v1/devices/pixoo-64/idle/special   # back to the weather now
```

**Random specials.** Each scheduled check (not the sunrise/sunset wake-ups) has
a `special_chance` probability (default `0.005`, about once every 2-3 days at a
15-minute interval; `0` turns it off) of starting a random special for
`special_minutes` (default 30). No roll happens while a special is already up.
The status shows `"special_random": true` for one picked this way. Helm values:
`weatherIdle.specialChance`, `weatherIdle.specialMinutes`.

A trigger paints at once, even during a hold, and stays the idle image until it
expires. Other API writes still pause it for `hold_minutes`, and it comes back
afterwards if it hasn't expired. The art lives in
`tools/pixelframes/scenes/specials.py`; `make animations` regenerates it.

#### Holidays (all day and all night)

The ferry set also has eight holiday conditions. On a matching day they replace
the weather from local midnight to midnight, still split into a day loop and a
night loop at the real sunrise and sunset:

| condition | dates | day | night |
|---|---|---|---|
| `new-year` | Dec 31, Jan 1 | ship dressed in flags, confetti, balloons | fireworks off the Space Needle and over the bay, gold-lit Needle |
| `lunar-new-year` | per-year table, 2025-2040 | red lanterns along the cabin, red/gold flags, firecrackers | glowing lanterns, red and gold fireworks |
| `valentines` | Feb 14 | pink sky, hearts rising off the deck | heart-shaped moon, pink deck lights |
| `st-patricks` | Mar 17 | Elliott Bay dyed green, rainbow with a pot of gold, shamrocks | green bay, green-lit Needle |
| `pride` | last Sunday in June (Seattle Pride Parade) | rainbow over the bay, Pride flag, rainbow flags | rainbow searchlights, rainbow Needle and deck lights |
| `independence-day` | Jul 4 | US flag, bunting, ship dressed in flags | red, white and blue fireworks reflected in the bay |
| `halloween` | Oct 31 | amber dusk, bats, jack-o'-lanterns on the decks | orange full moon with a witch crossing it, glowing jack-o'-lanterns |
| `christmas` | Dec 24, Dec 25 | snow, a decorated tree, wreath, string lights | the Christmas Ship: lit outline, light lines to the masts, lit tree and star |

The dates live in `manifest.json` (`"dates"`), so adding a holiday needs no Go
change. A date is `MM-DD` (every year), `YYYY-MM-DD` (one year),
`MM-N-DOW` (`11-4-thu`) or `MM-last-DOW` (`06-last-sun`); when two holidays
match one day, the first in the manifest wins. The local day is the
location's: displayd takes the UTC offset from the Open-Meteo reading (and the
pod's zone before the first reading), and wakes at local midnight so a
holiday starts and ends on time. A holiday paints even if the weather API is
down.

A triggered special still shows over a holiday and gives the panel back to it
when it ends; no random special is rolled on a holiday. Holidays can be
triggered like specials to preview them (`{"condition":"christmas"}`).
`GET .../idle` reports `holiday` (today's) and `holidays` (all of them).
`"holidays": false` in `weather_idle` (Helm: `weatherIdle.holidays`) turns
them off. The art lives in `tools/pixelframes/scenes/holidays.py`.

### Bus board

A `bus_boards` preset shows live arrival countdowns for a OneBusAway stop on a
frame-capable panel, on request, for a set time. The default `home` preset is
the northbound Route 21 stop at 35th Ave SW & SW Elmgrove St in West Seattle
(OneBusAway stop `1_22630`):

```json
"transit":    {"base_url": "https://api.pugetsound.onebusaway.org", "timeout_seconds": 10},
"bus_boards": [{"name": "home", "device": "pixoo-64", "poll_seconds": 30, "lookahead_minutes": 60,
                "stops": [{"id": "1_22630", "label": "35th Elmgrove", "routes": ["21"]}]}]
```

| field | default | notes |
|---|---|---|
| `device` | required | must accept frame uploads (the Pixoo) |
| `poll_seconds` | 30 | 20-300; at most one upstream request per stop per interval |
| `lookahead_minutes` | 60 | 5-180 |
| `stops[].id` | required | OneBusAway stop id; find it with `GET /v1/bus/stops` |
| `stops[].label` | required | shown on the board; letters, digits, space and dash |
| `stops[].routes` | all | route short names to show (`"21"`, `"C Line"`) |

Any invalid preset stops the service from starting.

**API key.** The key is read from `DISPLAYS_TRANSIT_KEY` and never from the
config file; startup fails if bus boards are configured without it. To get one:

1. Read Sound Transit's
   [Transit Data Terms of Use](https://www.soundtransit.org/help-contacts/business-information/open-transit-data-otd).
2. Email `oba_api_key@soundtransit.org` with the contact's first and last
   name, an email address (if different from the sender), a statement that you
   have read and agree to the Transit Data Terms of Use, and a one-line
   description of the use.
3. Allow up to 20 business days.
4. Store it as a Secret: `kubectl create secret generic -n displays displays-transit --from-literal=key=<key>`.

For a local smoke test `make run` uses the shared `TEST` key, which is rate
limited after a couple of calls.

**Showing a board.** A session takes the panel at once, repaints itself and
hands the panel back when it expires:

```bash
curl -sS -X POST $D/v1/devices/pixoo-64/bus -d '{"board":"home","duration_minutes":20}'
curl -sS $D/v1/devices/pixoo-64/bus          # board, until, last_paint, data_age_seconds,
                                             # clock_offset_ms, suspended_until, last_error
curl -sS -X DELETE $D/v1/devices/pixoo-64/bus   # end now; the weather loop repaints
curl -sS "$D/v1/bus/stops?lat=47.5302&lon=-122.3767&radius=150"   # find stop ids
```

`duration_minutes` defaults to 15 and is capped at 120. Starting a board on a
panel that already shows one replaces it. Sessions are not kept across a
restart.

**What the board shows.** Each route gets a coloured pill and its next two
arrivals in whole minutes. Countdowns are worked out for the moment the frame
lands and rounded down, so the board never promises more time than there is.
The soonest bus is exact; lower rows may read up to a minute low. Under a
minute reads `DUE` in amber. A countdown drawn in dim grey is unconfirmed:
there is no real-time prediction, the bus has not reported for more than 180 s,
or no poll has succeeded for 180 s. The strip above the board shows a green
Metro coach, or a red RapidRide coach when the soonest route is a lettered
line, under the weather the idle loop last read.

**Repaints and upload cost.** Each repaint uploads 20 frames, which takes
about 4.6 s. During that time the panel is not showing the board. Regular
repaints are therefore at least 60 s apart and are timed to land just after
the soonest countdown ticks down. A bus arriving or becoming due, a switch to
or from "no buses", and fresh data that moves the soonest bus earlier all
repaint at once. When OneBusAway is unreachable or rate limited, the board
keeps counting down from the times it has, and `last_error` says why.

**Who owns the panel.** The order is: a `text`/`frames`/`gif` write, then a
bus session, then the weather idle loop.

- A write during a session suspends the session for the write's
  `duration_seconds`, or 60 s otherwise. The board then repaints by itself.
- `clear` ends the session.
- Triggering a weather special ends the session.
- When a session ends, the weather loop repaints at once and resumes an
  unexpired special. Without a weather loop, the panel is cleared.
- `GET .../idle` also reports `session` and `transient_until`.

## Local development

```bash
make lint          # gofmt, vet, staticcheck, govulncheck, actionlint
go test ./...
make run           # example config, with the shared OneBusAway TEST key
curl -sS localhost:8080/v1/devices?probe=1
```

`make lint` runs the same targets CI runs; the linter versions are pinned in
the `Makefile`. CI additionally lints the `Dockerfile` (hadolint) and
`tools/pixelframes` (ruff).

`config.example.json` uses the placeholder reservations `10.0.0.61` /
`10.0.0.62`; edit it to match yours.

## Deploy

```bash
# once
kubectl -n displays create secret generic displays-api \
  --from-literal=token="$(openssl rand -hex 24)"

helm upgrade --install displays deploy/helm/displays \
  -n displays --create-namespace \
  -f deploy/helm/displays/examples/hcf-values.yaml
```

The chart (`deploy/helm/displays`) renders the ConfigMap, Deployment, Service,
optional Ingress, optional brightness-schedule CronJobs and NetworkPolicy from
values; `examples/hcf-values.yaml` holds
the house's panels, location and hostnames. It never renders a Secret: the API
token is read from `apiToken.existingSecret` (optional, so a missing Secret just
disables auth). One replica, `Recreate`, the security contexts and the GPU-node
exclusion are fixed in the templates, not values. `make chart-check` lints,
kubeconforms the rendered manifests and runs `go test ./deploy/helm/`, which
feeds the rendered `config.json` through `internal/config`.

Then add the UDM Pro DNS records (`displays.hcf` and
`*.hcf.haltcatchfire.io` → `10.0.0.200`) as described in
[`hcf-infra/docs/unifi-router-changes.md`](../hcf-infra/docs/unifi-router-changes.md).
The ingress, Service and NetworkPolicy path is described in
[`docs/networking.md`](docs/networking.md).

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
(`Channel/GetIndex` for the Pixoo, `GET /api/v1/device` for Awtrix), so it also
proves the IP still points at the right kind of device.

### Night brightness

`brightnessSchedule` renders two CronJobs that call the brightness API at
local-time transitions — `nightPercent` at `nightStart`, `dayPercent` at
`nightEnd` (the window may cross midnight):

```yaml
brightnessSchedule:
  enabled: true
  device: pixoo-64
  nightPercent: 10
  dayPercent: 100
  nightStart: "22:00"
  nightEnd: "07:00"
  timeZone: America/Los_Angeles   # IANA zone; cluster clocks are usually UTC
```

displayd has no scheduler of its own: the jobs are API clients, and brightness
is a panel-side setting nothing else in the chart changes, so the two
transitions are enough — they survive displayd restarts, the panel keeps the
value across its own power cycles, and a manual
`POST /v1/devices/<name>/brightness` holds until the next transition. Both
panel kinds support it (Awtrix maps 0-100 onto its 0-255 setting).

The job pods deliberately carry no `app.kubernetes.io/instance` label: the
egress NetworkPolicy selects the displayd pods by name+instance and allows
only the panel IPs, DNS and public HTTPS, while the jobs talk to the
in-cluster Service.
## Release

CI (`.github/workflows/ci.yml`) runs on every push to `main` and every pull
request, and publishes nothing:

- **lint** — `make lint` (gofmt, vet, staticcheck, govulncheck, actionlint)
- **dockerfile** — hadolint over the image build
- **python** — ruff over `tools/pixelframes`
- **test** — build, vet, tests, `make chart-check` (helm lint, kubeconform,
  rendered-config tests) and an image build

`.github/workflows/release.yml` publishes on a `vX.Y.Z` tag:

1. Bump `version` and `appVersion` in `deploy/helm/displays/Chart.yaml` to
   `X.Y.Z` and merge.
2. `git tag vX.Y.Z && git push origin vX.Y.Z`

The workflow fails before building if the tag is malformed or disagrees with
`Chart.yaml`. The lint job (same `make lint`, hadolint and ruff as CI), the
test suite and the chart checks all gate the publish jobs, so a red check means
nothing reaches GHCR. It then publishes:

- `ghcr.io/csubj/displays:{X.Y.Z, vX.Y.Z, sha-<commit>}` (linux/amd64, with a
  build-provenance attestation; no `latest`)
- `oci://ghcr.io/csubj/charts/displays` at `X.Y.Z` (attested too)

and checks both pull anonymously before creating the GitHub release with the
chart `.tgz` attached. Re-run a release with *Run workflow* and the existing
tag. Auth is the workflow `GITHUB_TOKEN`; no PAT. On the very first release, set
both GHCR packages to **public**, otherwise `verify-public` fails (and the
cluster could not pull them either).

```bash
helm install displays oci://ghcr.io/csubj/charts/displays --version X.Y.Z \
  -n displays --create-namespace -f my-values.yaml
```

## Layout

```
cmd/displayd/          service entrypoint
internal/device/       device model + interface
internal/device/pixoo/ Divoom Pixoo local API driver
internal/device/awtrix/Ulanzi TC002 (Awtrix NG) driver
internal/httpapi/      HTTP API
internal/registry/     config -> drivers
deploy/helm/displays/   Helm chart (config, deployment, service, ingress, netpol)
tools/pixelframes/     pixel-art animation generator (Python, stdlib only)
assets/                embedded animation sets (manifest + GIFs per set)
internal/animset/      manifest loader: weather reading -> GIF / frames
internal/idle/         weather idle loop
internal/weather/      Open-Meteo client
internal/transit/      OneBusAway client (cache, 429 cooldown)
internal/busboard/     arrival selection, countdowns, repaint planner, board rendering
internal/bussession/   timed bus board sessions
internal/panel/        per-panel content owner (write > bus session > idle)
internal/render/       RGB24 canvas and bitmap fonts
docs/devices/          per-panel setup and behaviour notes
docs/networking.md     cluster-to-panel path (ingress, NetworkPolicy, TLS)
```

## Roadmap

1. **Animation** — finish Awtrix frame support. Awtrix NG renders text, icons
   and a `draw` command list rather than raw frames; map `device.Frame` onto a
   pushed app (an animated GIF icon, or `draw` commands) instead, and add
   `PlayGIF` once the icon-URL path is confirmed. A
   `POST /v1/devices/{name}/gif` that takes an uploaded GIF, stores it and then
   points the panel at it would make the Pixoo path self-contained.
2. **Scenes / presets** — named layouts composed by the service, so callers ask
   for `weather` instead of pixel geometry.
3. **Event sources** — an in-service scheduler (time of day, sunrise/sunset) and
   a small set of webhooks, so the panels work without an external caller.
4. **State** — remember the last message per panel so a pod restart repaints
   instead of going blank.
