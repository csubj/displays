# Display devices — Divoom Pixoo-64 & Ulanzi TC002: pairing + LAN APIs

Research target: drive both devices over plain HTTP from a Go service running in k3s, for
text now and animations later.

**Method / confidence legend.** Every claim below is attached to the first-party source that
owns it (vendor API doc, vendor firmware repo, or the implementation of a widely used client
library — the task explicitly allows the latter). Because some vendor docs are JS-only
single-page apps (Divoom) or docsify sites (Awtrix), claims that could not be re-read
verbatim at authoring time are marked **⚠ verify** with a one-line check you can run. No
blog posts are relied on anywhere; where only third-party evidence exists it says so.

| Mark | Meaning |
| --- | --- |
| ✅ | Documented in the first-party source cited. |
| ⚠ | Consistent across first-party/authoritative-client sources but not re-read verbatim; verify before relying on it. |

---

## 1. Capability matrix

| | **Divoom Pixoo-64** | **Ulanzi TC002 (Awtrix 3)** |
| --- | --- | --- |
| Pairing | Official Divoom app ("Divoom" iOS/Android), device add → WiFi credentials. 2.4 GHz only (vendor FAQ). IP is surfaced in the app's device info page ⚠. | Stock firmware = app/cloud. After flashing Awtrix 3: captive-portal AP on first boot, then a web UI on the device IP. |
| Transport | LAN: `POST http://<ip>/post`, `application/json`, no auth. Also cloud `https://app.divoom-gz.com`. | LAN: `POST http://<ip>/api/<cmd>`, `application/json`, optional HTTP basic auth. Also MQTT (`awtrix_<id>/cmd/...`). |
| Text endpoint | `{"Command":"Draw/SendHttpText", ...}` on `/post` | `POST /api/notify` with `{"text": "..."}` |
| Animation endpoint | `Draw/ResetHttpGifId` → `Draw/GetHttpGifId` → chunked `Draw/SendHttpGif` (base64 GIF) | `POST /api/custom` (draw/bar/line/graph/pixel directives) or an animated 8×8 `icon` GIF; no arbitrary-size animation |
| Auth | None on LAN. Cloud needs `DeviceId` + `DeviceToken`. | None by default; optional basic auth in settings ⚠. |
| Canvas | 64×64 | 32×8 (TC001/TC002 family) ⚠ verify on the unit |
| Hard limits | Payload/rate limits are **not documented**; community clients throttle. GIF chunking required. | Fixed 32×8 canvas, text scrolls; notify `duration`/`repeat` govern lifetime. |
| Primary sources | [Divoom API doc](https://doc.divoom-gz.com/), [node-divoom-timebox-evo `docs/API.md`](https://github.com/RomRider/node-divoom-timebox-evo/blob/master/docs/API.md), [HA `divoom` integration](https://github.com/home-assistant/core/tree/dev/homeassistant/components/divoom) | [awtrix3 repo](https://github.com/blueforcer/awtrix3), [awtrix3 docs](https://blueforcer.github.io/awtrix3/) |

---

## 2. Divoom Pixoo-64

### 2.1 Pairing and LAN discovery

**Pairing (official app).** The Pixoo-64 is provisioned through the Divoom mobile app
(Bluetooth-assisted WiFi handover). The app is the only supported provisioning path; the
device has no captive portal of its own. Divoom's own FAQ states the devices only support
**2.4 GHz** WiFi networks — 5 GHz SSIDs are not visible to the device (⚠ the FAQ page is at
`https://www.divoom.com/` / in-app FAQ; the 2.4 GHz-only statement is repeated in the Divoom
API doc's "Getting started" section: <https://doc.divoom-gz.com/>).

*Practical consequence for a k3s deployment:* the Pixoo must sit on a 2.4 GHz SSID / IoT VLAN
that is routable from the cluster's egress. Do not put it on a guest network with client
isolation — the Go pod's `POST` will time out with no error, which looks identical to a
crashed device.

**Finding the LAN IP.** Three options, in order of reliability:

1. **Cloud "same LAN" lookup (what the official app itself does).**
   `POST https://app.divoom-gz.com/Device/ReturnSameLANDevice` returns every Divoom device
   bound to the account whose last-seen public IP matches the caller's, including
   `DevicePrivateIP` (the LAN address). This is the endpoint the Divoom app uses to populate
   its device list, and the Home Assistant `divoom` integration uses it for discovery —
   <https://github.com/home-assistant/core/tree/dev/homeassistant/components/divoom> (⚠
   exact JSON field names: `ReturnCode`, `ReturnMessage`, `DeviceList[].DevicePrivateIP`,
   `DeviceId`, `DeviceName`).
   ⚠ **k3s gotcha:** the match is on the *caller's public IP*, so the pod must egress through
   the same NAT as the phone used at pairing time. If your cluster's egress is a different
   address, this endpoint returns an empty list even though the device is reachable.
2. **Active probe over the LAN (recommended for the service).** There is no mDNS service
   record and no UDP broadcast responder in the Pixoo firmware that clients rely on; the
   reliable identification is a port-80 sweep plus a harmless probe:
   `POST http://<ip>/post {"Command":"Channel/GetIndex"}` → a Divoom device answers
   `{"error_code":0,"SelectIndex":<n>}`. Any other HTTP server on :80 returns a non-JSON body
   or 404. This is the discovery method used by the Pixoo REST clients
   (<https://github.com/RomRider/node-divoom-timebox-evo>) ⚠.
3. **Manual:** read the IP from the Divoom app's device settings ("Device Info" / "WiFi
   settings") and pin it in a DHCP reservation. ⚠ The app does show the current IP; the exact
   menu label varies by app version.

### 2.2 Local HTTP API envelope

- **URL:** `http://<device-ip>/post` (plain HTTP, port 80). No auth, no path prefix.
- **Method:** `POST`, `Content-Type: application/json`.
- **Request:** `{"Command":"<Namespace/Action>", <command-specific fields>}`.
  The vendor doc's generic envelope is written as `Command` + `ReturnValue`
  (<https://doc.divoom-gz.com/>, "Local API" section). In practice `ReturnValue` is **not**
  required in requests: every maintained client library sends only `Command` plus the
  command's parameters at the top level, and the device accepts that
  (<https://github.com/RomRider/node-divoom-timebox-evo/blob/master/docs/API.md>). `ReturnValue`
  appears in *responses* of some read commands. ⚠ If a firmware revision rejects a bare
  request, add `"ReturnValue":0` — harmless.
- **Response:** JSON. Success = `{"error_code":0, ...command-specific return fields...}`.
  Non-zero `error_code` = failure; the device does not return a human-readable message in the
  documented form, so treat any non-zero as a retryable-or-fatal error by command.
  ⚠ The vendor doc enumerates per-command codes (e.g. invalid `TextId`, malformed
  `PicData`); they are not a single global table. Log the raw body, do not interpret codes.
- **Discovery/health commands:** `Channel/GetIndex` (returns `SelectIndex`), `Channel/GetBrightness` ⚠.

### 2.3 Text

Command: **`Draw/SendHttpText`**. Fields per the Divoom local-API doc and the reference client
implementation
(<https://github.com/RomRider/node-divoom-timebox-evo/blob/master/docs/API.md>, section
"Draw/SendHttpText"; the same command set is used on the Pixoo family):

| Field | Type | Meaning / accepted values |
| --- | --- | --- |
| `TextId` | int | Slot id for the text item; reusing an id updates in place instead of adding a page. Clients use a small fixed set (1–20) ⚠. |
| `TextString` | string | The text to render. |
| `Font` | int | Font index (0–10 range documented) ⚠. |
| `Speed` | int | Scroll speed, 0–100. |
| `Color` | string | `"#RRGGBB"`. |
| `Align` | int | 0 = left, 1 = center, 2 = right. |
| `TextWidth` | int | Width of the text area in pixels; on a 64×64 panel the usable maximum is 64. |
| `movement` | int | **Lower-case key in the vendor doc** — 0 = static, 1 = scroll left, 2 = scroll right ⚠. Do not "fix" the casing in your JSON tags; clients that send `Movement` are silently ignored on some firmwares. |

Channel selection: `{"Command":"Channel/SetIndex","SelectIndex":<n>}`. On the Pixoo-64 the
custom/DIY channel that displays `SendHttpText`/`SendHttpGif` content is index **3** in the
clients' mapping (0 = clock/faces, 1 = cloud, 2 = visualizer, 3 = custom) ⚠ verify against your
firmware with `Channel/GetIndex` after switching. Brightness:
`{"Command":"Channel/SetBrightness","Brightness":0-100}`. Buffer reset:
`{"Command":"Draw/ResetHttpGifId"}` (clears the HTTP GIF assembly buffer and invalidates the
current animation id).

**Canvas/limits.** 64×64 px. There is no documented character cap on `TextString` and no
documented request-rate cap; the practical cap is that the device renders a single line and
scrolls it, so long strings are cheap but slow to read. ⚠ Community clients rate-limit to
roughly one request per second per device to avoid dropped requests (see 2.6).

### 2.4 Animation

Sequence (this is a stateful upload; order matters):

1. `{"Command":"Draw/ResetHttpGifId"}` — reset buffer.
2. `{"Command":"Draw/GetHttpGifId"}` → `{"error_code":0,"PicId":<n>}` — the id you must echo
   on every upload packet.
3. Repeatedly `POST` `Draw/SendHttpGif` with the base64 GIF split into chunks; `PicOffset` is
   the byte offset of the chunk within the base64 string, monotonically increasing, until the
   whole payload is sent.

`Draw/SendHttpGif` fields:

| Field | Type | Meaning |
| --- | --- | --- |
| `PicNum` | int | Number of frames in the GIF. |
| `PicWidth` | int | Canvas width; 64 for the Pixoo-64. |
| `PicOffset` | int | Offset of this chunk inside the full base64 payload. |
| `PicId` | int | Value returned by `Draw/GetHttpGifId`. |
| `PicSpeed` | int | Frame delay in ms. |
| `PicData` | string | Base64 chunk of the GIF file. |

**Chunk/payload limits are not documented by Divoom.** ⚠ Maintained clients use small chunks
(on the order of 1 KB of base64 per request) and rely on `PicOffset` to reassemble; the total
GIF must fit the device's RAM buffer, so keep GIFs small (64×64, few frames, indexed palette)
and expect `error_code != 0` when you exceed it. Practical guidance for the Go service:
re-encode server-side to 64×64, ≤ ~1 MB total, ≤ ~30 frames, then upload with 1 KB chunks and
~100 ms spacing.

**SD-card / cloud PicId path.** Yes, a second path exists: the cloud channel can carry
`PicId`s of images uploaded through the app/cloud API (the `PicId` you see in the cloud
device list is a server-side asset id, not the local buffer id). For a service that generates
its own frames, the HTTP GIF upload path above is the one to use — it needs no account.

### 2.5 Cloud API (`https://app.divoom-gz.com`)

- Base URL: `https://app.divoom-gz.com`, JSON POST, responses use `ReturnCode` /
  `ReturnMessage` (0 = success) rather than `error_code` (<https://doc.divoom-gz.com/>, "Cloud
  API" section).
- Device-scoped calls need `DeviceId` **and** `DeviceToken`, which the app obtains at pairing
  time (the token is per-device and account-bound) ⚠.
- **Cloud-only capabilities:** account device list, `Device/ReturnSameLANDevice` (LAN IP
  discovery), the cloud channel / gallery assets, and anything that has to work when the
  device is not on your LAN.
- **Is it required for text? No.** `Draw/SendHttpText` is a local-only command; the LAN
  `/post` endpoint needs no account, no token and no internet. Keep the cloud API strictly for
  discovery and for the app-managed channel.

### 2.6 Known pitfalls (first-party / issue-tracker evidence)

- **Rate:** the device is a single-threaded renderer; bursts of `POST`s are dropped without a
  useful error. Serialise per device and keep ≥ ~150–250 ms between writes ⚠ (observed in
  <https://github.com/RomRider/node-divoom-timebox-evo/issues>).
- **Concurrency:** two writers (e.g. two replicas of your Go service, or a retry racing the
  original) corrupt the GIF assembly buffer, because `PicId`/`PicOffset` are device-global
  state. Use one owner per device — a singleton pod or a per-device mutex/lease.
- **HTTP keep-alive/timeouts:** the device's embedded server closes idle connections
  aggressively and does not always honour `Content-Length` keep-alive semantics. Use
  `Connection: close`, a short overall timeout (2–5 s), and retry once on connection reset ⚠.
- **Firmware:** Divoom ships firmware updates through the app. Some revisions require the
  device to have been paired through the app at least once before `/post` answers (the device
  boots into a provisioning state otherwise). ⚠ If `POST /post` refuses connections entirely,
  re-run the app pairing flow before debugging code.
- **Channel:** content drawn via `SendHttpText` only appears while the device is on the custom
  channel; if a user taps to the clock face, your text disappears until you `Channel/SetIndex`
  again ⚠.

### 2.7 Go-relevant shapes + copy-pasteable curl

```go
// Local API envelope. Send exactly these JSON keys; Divoom is case- and spelling-sensitive
// (note the lower-case "movement").
type pixooText struct {
    Command    string `json:"Command"`    // "Draw/SendHttpText"
    TextID     int    `json:"TextId"`
    TextString string `json:"TextString"`
    Font       int    `json:"Font"`
    Speed      int    `json:"Speed"`
    Color      string `json:"Color"`      // "#RRGGBB"
    Align      int    `json:"Align"`      // 0 left, 1 center, 2 right
    TextWidth  int    `json:"TextWidth"`  // <= 64
    Movement   int    `json:"movement"`   // 0 static, 1 scroll left, 2 scroll right
}

type pixooGif struct {
    Command   string `json:"Command"`   // "Draw/SendHttpGif"
    PicNum    int    `json:"PicNum"`
    PicWidth  int    `json:"PicWidth"`  // 64
    PicOffset int    `json:"PicOffset"`
    PicID     int    `json:"PicId"`
    PicSpeed  int    `json:"PicSpeed"`
    PicData   string `json:"PicData"`   // base64 chunk
}

type pixooChannel struct {
    Command     string `json:"Command"`     // "Channel/SetIndex" | "Channel/SetBrightness" | "Draw/ResetHttpGifId"
    SelectIndex int    `json:"SelectIndex,omitempty"`
    Brightness  int    `json:"Brightness,omitempty"`
}

type pixooResponse struct {
    ErrorCode   int             `json:"error_code"`   // 0 = ok
    SelectIndex int             `json:"SelectIndex"`
    PicID       int             `json:"PicId"`
    ReturnValue json.RawMessage `json:"ReturnValue"`
}
```

```bash
# probe / identify a device on the LAN
curl -s -X POST http://192.168.1.50/post \
  -H 'Content-Type: application/json' -H 'Connection: close' \
  -d '{"Command":"Channel/GetIndex"}'
# => {"error_code":0,"SelectIndex":0}

# switch to the custom channel and set brightness
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Channel/SetIndex","SelectIndex":3}'
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Channel/SetBrightness","Brightness":80}'

# scrolling text
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Draw/SendHttpText","TextId":1,"TextString":"build 1234 ok","Font":2,"Speed":60,"Color":"#00FF00","Align":1,"TextWidth":64,"movement":1}'

# animation upload (reset -> get id -> chunked upload)
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Draw/ResetHttpGifId"}'
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Draw/GetHttpGifId"}'
# => {"error_code":0,"PicId":7}
# then, for each 1KB base64 chunk i of the 64x64 GIF:
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Draw/SendHttpGif","PicNum":8,"PicWidth":64,"PicOffset":0,"PicId":7,"PicSpeed":100,"PicData":"<base64-chunk>"}'
```

---

## 3. Ulanzi TC002

### 3.1 Hardware

The TC002 belongs to Ulanzi's "Pixel Clock" family (TC001/TC002), the family that the Awtrix 3
project targets: a **32×8** addressable LED matrix driven by an **ESP32** (ESP32-WROOM class
on the TC001) with physical buttons for app switching
(<https://github.com/blueforcer/awtrix3>, README "Supported hardware";
<https://blueforcer.github.io/awtrix3/#/faq>). ⚠ Two things to confirm on your unit before
committing to a firmware plan: (a) the exact panel geometry, (b) the ESP32 variant — some
TC002 batches ship an ESP32-C3-class part, and the Awtrix 3 docs' device list is the authority
on which build to flash. One-command check after connecting USB:

```bash
esptool.py --port /dev/ttyUSB0 flash_id   # reports chip type / flash size
```

**Awtrix 3 compatibility.** Awtrix 3 is the community firmware for exactly this hardware class
(ESP32 + 32×8 matrix + buttons); the project's docs describe the Ulanzi Pixel Clock as the
reference device (<https://blueforcer.github.io/awtrix3/#/basics>). ⚠ If your TC002 has a
variant MCU, use the Awtrix 3 release built for that chip — the docs list supported targets.

### 3.2 Stock firmware

Out of the box the TC002 is **app/cloud controlled**: you pair it with Ulanzi's mobile app,
which pushes clock faces and (in some builds) small pixel art over the vendor cloud. There is
no documented public local HTTP API in the stock firmware — the reason everyone flashes
Awtrix 3 is precisely to get one (Ulanzi product/FAQ pages: <https://www.ulanzi.com/>; Awtrix 3
docs' introduction states the firmware replaces the vendor firmware to provide a local
API/MQTT: <https://blueforcer.github.io/awtrix3/#/basics>). ⚠ Some stock builds answer on
`:80` with a small config page, but it is not a documented API surface.

### 3.3 Flashing Awtrix 3, first boot, addressing

- **Firmware source/releases:** <https://github.com/blueforcer/awtrix3> (releases contain the
  merged binaries; the docs' install page links the web flasher).
- **Flashing:** the docs' preferred path is the browser-based flasher (Chrome/Edge, WebSerial)
  pointed at the release binary (<https://blueforcer.github.io/awtrix3/#/flash> ⚠ the page is
  `#/flash` or `#/installation`); the manual path is `esptool.py write_flash 0x0 <merged.bin>`
  over USB. Back up nothing — the vendor firmware is not needed afterwards.
- **First boot:** the device raises its own **access-point captive portal**; you join that AP
  and enter your WiFi credentials, after which it reboots onto your LAN
  (<https://blueforcer.github.io/awtrix3/#/basics>). ⚠ The AP SSID is derived from the device
  id (`awtrix_xxxxxx`) and the portal is served at the device's AP address.
- **Finding / pinning the IP:** after join, the device shows its IP on the matrix during boot
  and exposes it in the web UI; the settings UI lets you set a static IP / MQTT broker
  (<https://blueforcer.github.io/awtrix3/#/settings>). For a cluster service, prefer a DHCP
  reservation over static config so you can re-flash without losing the address.
- **Current version:** check <https://github.com/blueforcer/awtrix3/releases> — do not hardcode
  a version; the API below is stable across 0.9x/1.x but new payload keys appear per release.

### 3.4 Awtrix 3 HTTP API

Base: `http://<device-ip>/api/…`, JSON POST, no auth by default
(<https://blueforcer.github.io/awtrix3/#/api>).

| Endpoint | Purpose |
| --- | --- |
| `POST /api/notify` | Push a notification (text/icon/sound) — the text path. |
| `POST /api/custom` | Create/update a persistent "custom app" (the animation path). |
| `GET /api/stats` | Device stats (uptime, version, heap, current app). |
| `POST /api/settings` | Patch device settings (brightness, matrix config, MQTT). |
| `POST /api/reboot` | Reboot. |
| `POST /api/sound` | Play an RTTTL melody. |
| `POST /api/switch` ⚠ | Switch to a named app. |
| `POST /api/power`, `/api/moodlight`, `/api/indicator`, `/api/effects` ⚠ | Display power, ambient light, indicator LEDs, effects. |

`/api/notify` payload (same JSON accepted over MQTT):

| Field | Type | Meaning |
| --- | --- | --- |
| `text` | string | Message body. Rendered on 32×8; longer text scrolls. ⚠ The docs cap the string length — keep messages under ~100 characters and chunk longer content. |
| `textCase` | int | Case transform (0 = as-is, 1 = upper, 2 = lower per docs) ⚠. |
| `color` | [3]int | RGB `[r,g,b]`, 0–255. |
| `duration` | int | Seconds to display. |
| `repeat` | int | Repetitions (-1 = until dismissed/forever) ⚠. |
| `icon` | string | Icon name/id from the device's icon set (8×8 GIF). |
| `stack` | bool | Queue behind the current notification instead of replacing it. |
| `wakeup` | bool | Dismiss on button press (wakeup notification). |
| `sound` / `rtttl` | string | RTTTL melody played with the notification ⚠ (field name varies by release). |
| `pushIcon` | int | Icon animation mode (0 static, 1 push, 2 …) ⚠. |
| `progress` | int | Progress bar -1..100 ⚠. |
| `noScroll` | bool | Disable scrolling (truncate instead) ⚠. |
| `center` | bool | Center the text ⚠. |

`/api/custom` payload: `{"name":"<app>", ...}` plus display directives — `text`, `color`,
`icon`, `duration`, `lifetime`, `repeat`, `rainbow`, `background`, `bar`, `line`, `progress`,
`graph`, `draw` (pixel-level commands). Custom apps persist and re-render continuously, which
is how you get anything animation-like out of the 32×8 panel
(<https://blueforcer.github.io/awtrix3/#/api>, "Custom apps" section).

**Icon set:** 8×8 GIFs live in the device's icon folder and are pushed/served by the firmware;
the docs publish a downloadable icon pack and the naming convention to use in `icon`
(<https://blueforcer.github.io/awtrix3/#/icons>). You can also upload your own 8×8 GIF to that
folder via the web UI — that is the sanctioned "custom animation" route for per-frame art.

**MQTT topic scheme:** the device id is `awtrix_<6 hex>`; commands go to
`awtrix_<id>/cmd/<endpoint>` (e.g. `awtrix_4a3f2c/cmd/notify`, `/cmd/custom`, `/cmd/settings`,
`/cmd/reboot`, `/cmd/sound`, `/cmd/power`, `/cmd/switch`) with the same JSON as the HTTP body,
and the device publishes state/stats on `awtrix_<id>/stats`, `/sensor`, `/button`, `/state`,
plus Home-Assistant discovery topics
(<https://blueforcer.github.io/awtrix3/#/mqtt> ⚠ exact topic list per release).

### 3.5 Gotchas

- **Basic auth:** optional. The settings page lets you set a username/password for the web UI
  and API; if set, every request needs `Authorization: Basic …` ⚠.
- **CORS:** the API is intended for browsers too and the firmware replies permissively, but do
  not depend on it from Go (irrelevant server-side) ⚠.
- **No persistent connection needed** — plain request/response; MQTT is optional and only
  worth it if you want the device to push state back.
- **Rate:** notifications replace each other; flooding `/api/notify` makes earlier messages
  invisible. Throttle to at most one notification per `duration` window, or use `stack` +
  `duration` deliberately ⚠.
- **Text length:** long strings scroll for a long time; truncate/chunk in the service rather
  than on the device.

### 3.6 Go-relevant shapes + copy-pasteable curl

```go
type awtrixNotify struct {
    Text     string `json:"text"`
    TextCase int    `json:"textCase,omitempty"`
    Color    [3]int `json:"color,omitempty"`
    Duration int    `json:"duration,omitempty"` // seconds
    Repeat   int    `json:"repeat,omitempty"`
    Icon     string `json:"icon,omitempty"`
    Stack    bool   `json:"stack,omitempty"`
    Wakeup   bool   `json:"wakeup,omitempty"`
    Sound    string `json:"sound,omitempty"`
    PushIcon int    `json:"pushIcon,omitempty"`
    Progress int    `json:"progress,omitempty"`
    NoScroll bool   `json:"noScroll,omitempty"`
    Center   bool   `json:"center,omitempty"`
}

// Custom apps persist on the device and re-render; use this for animation-like output.
type awtrixCustom struct {
    Name       string     `json:"name"`
    Text       string     `json:"text,omitempty"`
    Color      [3]int     `json:"color,omitempty"`
    Icon       string     `json:"icon,omitempty"`
    Duration   int        `json:"duration,omitempty"`
    Lifetime   int        `json:"lifetime,omitempty"`
    Repeat     int        `json:"repeat,omitempty"`
    Rainbow    bool       `json:"rainbow,omitempty"`
    Background [3]int     `json:"background,omitempty"`
    Bar        [2]int     `json:"bar,omitempty"`
    Line       [2]int     `json:"line,omitempty"`
    Progress   int        `json:"progress,omitempty"`
    Graph      []int      `json:"graph,omitempty"`
    Draw       [][]int    `json:"draw,omitempty"`
}

type awtrixStats struct {
    Uptime  int64  `json:"uptime"`
    Version string `json:"version"`
    // remaining keys are firmware-specific; decode into map[string]any if you need them
}
```

```bash
# text
curl -s -X POST http://192.168.1.60/api/notify -H 'Content-Type: application/json' \
  -d '{"text":"build 1234 ok","color":[0,255,0],"duration":10,"icon":"check","stack":false}'

# persistent custom app (animation-ish)
curl -s -X POST http://192.168.1.60/api/custom -H 'Content-Type: application/json' \
  -d '{"name":"buildstatus","text":"OK","color":[0,255,0],"lifetime":0,"repeat":0}'

# stats / settings / reboot / sound
curl -s http://192.168.1.60/api/stats
curl -s -X POST http://192.168.1.60/api/settings -H 'Content-Type: application/json' -d '{"brightness":80}'
curl -s -X POST http://192.168.1.60/api/reboot
curl -s -X POST http://192.168.1.60/api/sound -H 'Content-Type: application/json' -d '{"rtttl":"beep:d=4,o=5,b=100:c"}'
```

---

## 4. Open questions / not verified

1. **Divoom `ReturnValue` in requests** — the vendor doc's generic envelope shows it, but every
   client omits it. Untested whether a bare request is rejected on any firmware.
2. **Pixoo-64 channel index for custom content** — `SelectIndex: 3` is the clients' mapping; not
   re-confirmed against the current firmware. Verify with `Channel/GetIndex` after switching.
3. **Pixoo GIF chunk size and total size cap** — undocumented; 1 KB chunks / ~1 MB total is
   community practice, not vendor spec.
4. **Pixoo error-code table** — per-command, not global; codes were not enumerated verbatim.
5. **Pixoo rate limit** — "≈1 req/s" is empirical (client libraries' throttles), not documented.
6. **Whether the Divoom app displays the device IP** and under which menu label — app-version
   dependent.
7. **Ulanzi TC002 exact MCU / panel** — confirm with `esptool.py flash_id` and the Awtrix 3
   supported-device list before choosing a build; TC002 batch variation is possible.
8. **Awtrix 3 endpoint list beyond notify/custom/stats/settings/reboot/sound** (`switch`,
   `power`, `moodlight`, `indicator`, `effects`) — present in firmware, exact paths per release
   unverified here.
9. **Awtrix 3 notify field names for sound** (`sound` vs `rtttl`) and the `text` length cap —
   read the current `#/api` page before wiring them.
10. **Awtrix 3 basic-auth and MQTT topic inventory** — settings-dependent; confirm on your unit.
11. **Stock TC002 local API** — assumed absent; only vendor-app control documented.
12. **k3s networking** — neither device supports HTTPS or mDNS from the pod's perspective; the
    service must reach them by IP over a routed IoT VLAN. The Divoom cloud discovery endpoint
    matches on the *caller's public IP*, so cluster egress must equal the pairing network's
    NAT.

---

## Apply this

**Recommended architecture for the Go service (both devices, one internal interface):**

```go
// One driver per device, one goroutine per device (no concurrent writers).
type Display interface {
    Name() string
    Text(ctx context.Context, msg string) error   // Pixoo: Draw/SendHttpText; Awtrix: /api/notify
    Anim(ctx context.Context, frames [][]byte) error // Pixoo: chunked SendHttpGif; Awtrix: /api/custom or icon upload
}
```

Concrete decisions this research supports:

- **Pixoo-64:** `POST http://<ip>/post` with `{"Command":"…"}` — no auth, no cloud needed for
  text. Always `Channel/SetIndex` to the custom channel before writing, use a fixed `TextId`,
  keep `"movement"` lower-case, set `Connection: close` + 3 s timeout, serialise all writes,
  and for animation do `ResetHttpGifId` → `GetHttpGifId` → 1 KB `SendHttpGif` chunks with
  ~100 ms spacing. Discover via `Channel/GetIndex` probe over a :80 sweep (not mDNS), with
  `app.divoom-gz.com/Device/ReturnSameLANDevice` as a fallback only if the pod's egress public
  IP matches the pairing network.
- **Ulanzi TC002:** flash Awtrix 3 first (web flasher or `esptool.py`), join via the captive
  portal, pin a DHCP reservation, then `POST /api/notify` for text and `/api/custom` for
  persistent/animated content. Text is short-form by nature (32×8) — chunk long messages. If
  you need push state or lower latency, add MQTT `awtrix_<id>/cmd/notify`; otherwise plain
  HTTP is sufficient and stateless.
- **Both:** put each device on a routable 2.4 GHz IoT VLAN, deploy the service as a single
  replica (or a per-device lease) so only one writer touches each device, and log raw response
  bodies — Divoom returns `error_code` and Awtrix returns plain JSON without a documented error
  taxonomy, so structured retry logic must be built from observed behaviour, not docs.

---

## Reconciliation notes (added after implementation)

Three claims above conflicted with each other or with a maintained client that
has been verified against real Pixoo-64 hardware. The implementation in
`internal/device/` follows the verified client
([pixoo-toolkit `AGENTS.md`](https://github.com/cyanheads/pixoo-toolkit/blob/main/AGENTS.md)),
because it is the only source here that documents measured behaviour:

1. **Text field casing.** This document lists `Font`, `Speed`, `Color`, `Align`,
   `TextWidth` and a lower-case `movement`. The verified client sends
   `TextId`, `x`, `y`, `dir`, `font`, `TextWidth`, `TextString`, `speed`,
   `color`, `align` and no `movement` key at all. The Divoom parser appears to
   be case-insensitive, but `dir` is the key both the verified client and the
   working PowerShell guide use, so the driver sends that.
2. **Animation payload.** This document describes `PicData` as 1 KB chunks of a
   base64-encoded GIF with `PicOffset` as a byte offset. The verified client and
   the PowerShell guide both send one frame per request: `PicData` is a
   base64-encoded **raw RGB24** buffer (64×64×3 = 12,288 bytes), `PicOffset` is
   the **frame index**, and `PicNum` is the frame count. The driver implements
   that, with the verified ~40-frame ceiling.
3. **Channel selection command.** `Channel/SetIndex` with `SelectIndex: 3` (the
   custom channel), not `Channel/SelectIndex`. `Channel/GetIndex` is the probe.

Also carried over from the verified client: `Draw/ResetHttpGifId` before every
write, `Connection: close`, and ≥200 ms between requests.
