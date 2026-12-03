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

| | **Divoom Pixoo-64** | **Ulanzi TC002 (Awtrix NG)** |
| --- | --- | --- |
| Pairing | Official Divoom app ("Divoom" iOS/Android), device add → WiFi credentials. 2.4 GHz only (vendor FAQ). IP is surfaced in the app's device info page ⚠. | Stock firmware = app/cloud. After flashing Awtrix NG: setup hotspot (TC001/DIY) or the TC002 USB installer, then a web UI on the device IP, reachable as `awtrixng-<6 MAC chars>.local`. |
| Transport | LAN: `POST http://<ip>/post`, `application/json`, no auth. Also cloud `https://app.divoom-gz.com`. | LAN: `POST http://<ip>/api/v1/<resource>`, `application/json`, optional HTTP basic auth. Also MQTT (`<prefix>/cmd/...`). |
| Text endpoint | `{"Command":"Draw/SendHttpText", ...}` on `/post` | `POST /api/v1/notifications` with `{"text": "..."}`; dismiss with `DELETE /api/v1/notifications/active` |
| Animation endpoint | ✅ `Draw/ResetHttpGifId` → `Draw/GetHttpGifId` → per-frame `Draw/SendHttpGif` (base64 raw RGB24, under the id the panel returned), **or** `Device/PlayTFGif` `FileType:2` with a LAN URL, which makes the panel download and loop a real GIF | No raw frames: `PUT /api/v1/apps/pushed/{name}` with an animated GIF icon (TC002 also accepts GIF/JPEG/PNG URLs) or `draw` commands; no arbitrary-size frame upload |
| Auth | None on LAN. Cloud needs `DeviceId` + `DeviceToken`. | None by default; optional HTTP basic auth on the device. |
| Canvas | 64×64 | TC002: built-in 52×16 ✅. TC001/DIY ESP32/ESP32-S3: 8 rows, 32–128 wide. |
| Hard limits | ✅ ≤40 animation frames, ~200 ms between writes (single-threaded renderer); animation id must come from `Draw/GetHttpGifId`; `error_code` is returned even when a `PlayTFGif` download fails. | Strict validation (unknown key → `422`, wrong `Content-Type` → `415`), `text` ≤ 8192 bytes, notification queue 32, 50 pushed apps. |
| Primary sources | [Divoom API doc](https://doc.divoom-gz.com/), [node-divoom-timebox-evo `docs/API.md`](https://github.com/RomRider/node-divoom-timebox-evo/blob/master/docs/API.md), [HA `divoom` integration](https://github.com/home-assistant/core/tree/dev/homeassistant/components/divoom) | [awtrix-ng repo](https://github.com/Blueforcer/awtrix-ng) (incl. `docs/api/openapi.yaml`), [awtrix-ng docs](https://blueforcer.github.io/awtrix-ng/) |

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

Two paths exist and they behave very differently. Both were measured on the house Pixoo-64
(firmware as of 2026-12); the client libraries disagree about the first one, which is why the
second is the reliable route.

**Path A — uploaded frames (`Draw/SendHttpGif`).** ✅ verified on hardware

1. `{"Command":"Draw/ResetHttpGifId"}` — clears the assembly buffer. ⚠ It does **not** reset the
   animation-id counter: a `Draw/GetHttpGifId` immediately afterwards still returned the last
   used id (26 in our run, where 1 was assumed).
2. `{"Command":"Draw/GetHttpGifId"}` → `{"error_code":0,"PicId":<n>}` — the id every frame of
   this upload must carry. An upload under a hardcoded or stale id is accepted
   (`error_code: 0`) but leaves a single frozen frame on screen.
3. One `POST` per frame: `PicOffset` = frame index, `PicNum` = total frames, `PicData` = base64
   of that frame's raw RGB24 pixels (`64*64*3` bytes). The panel plays and loops the animation
   once the last frame of its id has arrived.

| Field | Type | Meaning |
| --- | --- | --- |
| `PicNum` | int | Total frames in this animation. |
| `PicWidth` | int | Canvas width; 64 for the Pixoo-64. |
| `PicOffset` | int | Frame index, 0-based — **not** a byte offset. |
| `PicID` | int | Id returned by `Draw/GetHttpGifId`. Note the casing split: `PicID` in the request, `PicId` in the reply. |
| `PicSpeed` | int | Per-frame delay in ms. |
| `PicData` | string | Base64 of one frame's raw RGB24 pixels — not of a GIF file. |

Variants that do **not** work on this firmware (each was run and watched):

- hardcoded `PicID` (e.g. `1`, as in `4ch1m/pixoo-rest`) → frozen frame;
- `PicNum: 1` with an incrementing `PicID` per frame (the `SomethingWithComputers/pixoo` `push()`
  pattern) → every frame becomes its own one-frame animation, so it plays through once as the
  frames arrive and then stops.

The vendor doc describes `PicData` as a base64 GIF split into chunks with `PicOffset` as a byte
offset; that reading does not match observed behaviour, and the maintained clients send
per-frame pixels. ⚠ Limits: keep to ≤40 frames (clients report crashes above ~40) and pace
uploads (~200 ms), since the renderer is single-threaded.

**Path B — `Device/PlayTFGif` with a URL.** ✅ verified on hardware

`{"Command":"Device/PlayTFGif","FileType":2,"FileName":"http://<lan-host>/x.gif"}` makes the
panel download and loop the GIF itself: no frame ceiling, no upload pacing, and a real GIF
rather than pushed pixels. `FileType` is 0 for a file on the panel's SD card, 1 for a directory
of files, 2 for a URL. The command answers `{"error_code":0}` *before* the download, so it
reports success even for an unreachable URL — confirm delivery out of band (the fetch shows up
in the file host's access log; ours appeared from the panel's IP within a second). The URL must
be reachable from the panel, so a cluster-internal Service name will not do.

**SD-card / cloud PicId path.** A second, unrelated id space exists: the cloud channel carries
`PicId`s of images uploaded through the app/cloud API (the `PicId` in the cloud device list is a
server-side asset id, not the local buffer id). For a service that generates its own frames, the
two paths above are the ones to use — neither needs an account.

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
- **Animation id:** the upload id is device-global state the client must read, not invent
  (`Draw/GetHttpGifId`). `Draw/ResetHttpGifId` does not reset it, and frames sent under a stale id
  are acknowledged with `error_code: 0` yet leave a frozen frame — a silent failure, so use the
  returned id rather than a local counter.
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
    PicID     int    `json:"PicID"`    // id from Draw/GetHttpGifId
    PicSpeed  int    `json:"PicSpeed"`
    PicData   string `json:"PicData"`   // base64 of one frame's raw RGB24 pixels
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
# => {"error_code":0,"PicId":7}   (note: ResetHttpGifId did NOT roll this back)
# then, for each frame i, send that frame's raw RGB24 pixels, base64 encoded.
# Every frame carries the id the panel just reported; PicOffset is the frame index.
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Draw/SendHttpGif","PicNum":8,"PicWidth":64,"PicOffset":0,"PicID":7,"PicSpeed":100,"PicData":"<base64 of 64*64*3 raw rgb bytes>"}'

# or let the panel fetch and loop a real GIF (no frame ceiling, but error_code is
# returned before the download, so verify with the file host's access log)
curl -s -X POST http://192.168.1.50/post -H 'Content-Type: application/json' \
  -d '{"Command":"Device/PlayTFGif","FileType":2,"FileName":"http://192.168.1.13:8000/pixoo-test.gif"}'
```

---

## 3. Ulanzi TC002

### 3.1 Hardware

The TC002 belongs to Ulanzi's "Pixel Clock" family (TC001/TC002). Awtrix NG — the successor to
Awtrix 3, rewritten from scratch — lists its targets explicitly: **ESP32** (Ulanzi TC001, AWTRIX 2,
DIY) with 8 rows and 32–128 columns, **ESP32-S3** DIY (8 rows, 32–128 wide), and the **TC002** with
its built-in 52×16 display and speaker (<https://github.com/Blueforcer/awtrix-ng>, README "Which
clock does what"). ⚠ The chip decides the build: ESP32 and ESP32-S3 have separate firmware, the
TC002 has its own installer image, and TC001 batches ship an ESP32-WROOM-class part. Confirm with
`esptool.py --port /dev/ttyUSB0 flash_id` before flashing.

**Awtrix NG is not Awtrix 3.** The firmware was rewritten and has **its own API**: endpoints,
payload keys, timing units and MQTT topics all differ, and unknown keys are rejected instead of
ignored. Integrations written for Awtrix 3 need an update
(<https://blueforcer.github.io/awtrix-ng/guides/migrating-from-awtrix3/>). Everything below
describes Awtrix NG.

### 3.2 Stock firmware

Out of the box the TC002 is **app/cloud controlled**: you pair it with Ulanzi's mobile app, which
pushes clock faces and (in some builds) small pixel art over the vendor cloud. There is no
documented public local HTTP API in the stock firmware — the reason to flash Awtrix NG is precisely
to get one (Ulanzi product/FAQ pages: <https://www.ulanzi.com/>; Awtrix NG replaces the vendor
firmware to provide a local API/MQTT: <https://blueforcer.github.io/awtrix-ng/>). ⚠ Some stock
builds answer on `:80` with a small config page, but it is not a documented API surface.

### 3.3 Flashing Awtrix NG, first boot, addressing

- **Firmware source/releases:** <https://github.com/Blueforcer/awtrix-ng> (PolyForm Noncommercial
  licence). Release notes: <https://blueforcer.github.io/awtrix-ng/releases/>.
- **Flashing:** TC001 and DIY ESP32/ESP32-S3 clocks from the browser flasher (Chrome/Edge,
  WebSerial) at <https://blueforcer.github.io/awtrix-ng/getting-started/flashing/>; the TC002 with
  the USB installer for Windows, macOS and Linux at
  <https://blueforcer.github.io/awtrix-ng/tc002/getting-started/tc002/#get-the-installer>. Later
  updates come through the web UI, and the Ulanzi firmware can be restored.
- **First boot:** a TC001/DIY clock raises a setup hotspot you join to enter WiFi credentials
  (<https://blueforcer.github.io/awtrix-ng/getting-started/first-boot/>); the TC002 installer takes
  the credentials during setup.
- **Addressing:** the clock shows its address after start; its name is `awtrixng-` plus the last six
  MAC characters, so `http://awtrixng-a1b2c3.local` reaches the web UI (README "Get started"). For a
  cluster service, pin a **DHCP reservation** rather than a static IP, and note that mDNS from a pod
  is unreliable — use the IP.
- **Version:** do not hardcode one. The API is versioned under `/api/v1` and the exact schema ships
  in the repository as <https://github.com/Blueforcer/awtrix-ng/blob/main/docs/api/openapi.yaml>;
  the human-readable field tables are in
  <https://blueforcer.github.io/awtrix-ng/reference/payload/>.

### 3.4 Awtrix NG HTTP API

Base: `http://<device-ip>/api/v1/…`, JSON bodies. HTTP basic auth is optional and configured on the
device (the OpenAPI document declares `basicAuth` as the security scheme); the default build accepts
unauthenticated LAN requests.

| Endpoint | Purpose |
| --- | --- |
| `POST /api/v1/notifications` | Show a notification — the text path. |
| `DELETE /api/v1/notifications/active` | Dismiss the notification on screen. |
| `DELETE /api/v1/notifications/{name}` | Dismiss a named notification wherever it is queued. |
| `PUT /api/v1/apps/pushed/{name}` | Create/update a pushed app that joins the rotation. |
| `DELETE /api/v1/apps/{name}` | Remove an app (any kind). |
| `PUT /api/v1/apps/active` · `POST /api/v1/apps/next` / `previous` | Switch or step apps. |
| `GET /api/v1/device` | Device state and statistics (reachability probe). |
| `GET /api/v1/version` | Firmware version. |
| `PATCH /api/v1/settings` | Update a subset of settings (brightness 0-255, uppercase, scroll defaults, …). |
| `PATCH /api/v1/display` | Display power and the global weather overlay. |
| `GET /api/v1/capabilities` | Effect, overlay, font, transition and hardware lists. |
| `POST /api/v1/audio/play` · `/api/v1/audio/stop` | Play or stop a melody, MP3 or radio station. |
| `POST /api/v1/device/reboot` | Reboot. |

Notification payload (`POST /api/v1/notifications`, the same object over MQTT) — full field tables
at <https://blueforcer.github.io/awtrix-ng/reference/payload/>:

| Field | Type | Meaning |
| --- | --- | --- |
| `text` | string or array | Message body, or `[{"text":…,"color":…}]` pieces. UTF-8, up to 8192 bytes; wider than the panel scrolls. |
| `textColor` | `"#RRGGBB"` / `[r,g,b]` / `"palette"` | Text colour. `textColor` replaced Awtrix 3's `color`. |
| `textCase` | `inherit` · `upper` · `asTyped` | Case transform; `inherit` follows the global `uppercase` setting. |
| `scroll` | object or string | Text motion: `mode` (`static`/`wrap`/`loop`/`bounce`), `direction`, `entry`, `whenFits`, `speed` (percent of the base rate, 0-200), `gap`, `holdMs`. Replaced `noScroll`/`scrollSpeed`. |
| `durationMs` | int (ms) | How long it is shown. Awtrix 3's `duration` was in seconds. |
| `lifetimeMs` · `lifetimeExpiry` | int (ms) · `remove`/`mark` | Expiry behaviour; `lifetimeMode` numbers became words. |
| `repeat` | int | Scroll runs; `0` is off (stays for `durationMs`), not `-1`. |
| `icon` · `iconMode` | string · `fixed`/`pushOnce`/`push` | Icon ID (≤64 chars), a `data:image/gif;base64,…` / `data:image/jpeg;base64,…` URL, or on a TC002 an http(s) image URL. `iconMode` replaced `pushIcon`. |
| `stack` | bool | **Default `true`**: queue behind the current notification. `false` replaces it. |
| `hold` | bool | Stay until dismissed; ignores `durationMs`. |
| `wakeup` | bool | Show even while the display is switched off. |
| `sound` | string / object | Melody name, `{"rtttl":…}`, `{"file":…}` or a list; `loop: true` repeats while shown. |
| `draw` · `effect` · `overlay` · `palette` · `barChart` · `lineChart` · `progress` | - | Visual extras; effect and overlay names must exist in `GET /api/v1/capabilities`. |

`PUT /api/v1/apps/pushed/{name}` takes the same visual keys (name pattern
`[A-Za-z0-9_-]{1,32}`); an array payload creates indexed apps `{name}0..n`. Pushed apps are **not
persisted** across a reboot — content that must survive belongs in a script
(`PUT /api/v1/apps/script/{name}`).

**Icons:** icon IDs come from the device's icon set (an 8×8 GIF folder on 32×8 clocks, larger on a
TC002), and can also be inlined as a data URL. The community gallery at <https://awtrix.de/icons>
has the packs.

**MQTT:** Awtrix NG listens on `<prefix>/cmd/…`, where `<prefix>` is the configured `mqttPrefix`
(default: the device's twelve-character MAC). Commands mirror the HTTP routes — `cmd/notify`,
`cmd/apps/pushed/<name>`, `cmd/apps/next`, `cmd/apps/switch`, `cmd/settings` — with the same JSON,
and an empty payload deletes a pushed app. Each command is answered on `<topic>/result`, and the
device publishes retained state under `<prefix>/state/…`. MQTT is off until enabled
(`PUT /api/v1/system {"mqttEnabled":true,"mqttHost":…,"mqttPrefix":…}` plus a reboot)
(<https://blueforcer.github.io/awtrix-ng/guides/mqtt/>).

### 3.5 Gotchas

- **Strict validation.** Awtrix NG rejects the whole payload with `422 validationFailed` and names
  the offending key in `field`; nothing is stored. This is deliberate — migrate by reading the error.
- **Content-Type is mandatory.** A `PUT`/`PATCH`/`POST` with a non-JSON `Content-Type` fails with
  `415` before the body is read; `curl -d` alone sends a form header.
- **An empty body is not a delete.** `PUT /api/v1/apps/pushed/x` with `{}` is a validation error;
  removal is `DELETE /api/v1/apps/x`.
- **Brightness and colour are sticky.** A settings patch that omits them keeps the previous values.
- **Notification queue.** 32 notifications may be queued; one more is refused with `507`. A `hold`
  notification stops the queue behind it.
- **Rate.** Notifications replace or queue rather than interleave; a flood makes earlier messages
  invisible. Throttle to at most one notification per `durationMs` window.
- **No raw-pixel API.** The clock renders text, icons, charts and a `draw` command list; there is no
  "send a 52×16 RGB frame" call. Animation means an animated GIF icon (TC002 can also fetch a
  GIF/JPEG/PNG from a URL) or `draw` commands the firmware re-renders.
- **Text length.** Long strings scroll for a long time; truncate/chunk in the service rather than on
  the device. The API caps `text` at 8192 bytes.
- **No TLS on the device hop** and no certificate management: keep it LAN-only.

### 3.6 Go-relevant shapes + copy-pasteable curl

```go
// POST /api/v1/notifications and PUT /api/v1/apps/pushed/{name} share these keys.
type awtrixPayload struct {
    Text       string     `json:"text,omitempty"`
    TextColor  []int      `json:"textColor,omitempty"` // or "#RRGGBB", or "palette"
    TextCase   string     `json:"textCase,omitempty"`  // inherit|upper|asTyped
    DurationMs int        `json:"durationMs,omitempty"` // milliseconds
    LifetimeMs int        `json:"lifetimeMs,omitempty"`
    Repeat     int        `json:"repeat,omitempty"`
    Icon       string     `json:"icon,omitempty"`
    IconMode   string     `json:"iconMode,omitempty"` // fixed|pushOnce|push
    Stack      *bool      `json:"stack,omitempty"`    // device default is true
    Hold       bool       `json:"hold,omitempty"`
    Wakeup     bool       `json:"wakeup,omitempty"`
    Scroll     *awtrixScroll `json:"scroll,omitempty"`
    Draw       [][]any    `json:"draw,omitempty"`
}

type awtrixScroll struct {
    Mode      string `json:"mode,omitempty"`      // static|wrap|loop|bounce
    Direction string `json:"direction,omitempty"` // left|right
    Speed     int    `json:"speed,omitempty"`     // percent of the base rate
    Gap       int    `json:"gap,omitempty"`
    HoldMs    int    `json:"holdMs,omitempty"`
}

// GET /api/v1/device returns a large state document; decode into map[string]any
// unless you need specific fields (the schema is in docs/api/openapi.yaml).
type awtrixVersion struct {
    Version string `json:"version"`
}
```

```bash
# notification (text path)
curl -s -X POST http://192.168.1.60/api/v1/notifications \
  -H 'Content-Type: application/json' \
  -d '{"text":"build 1234 ok","textColor":"#00FF00","durationMs":10000,"icon":"check","stack":false}'

# pushed app (joins the rotation; DELETE to remove)
curl -s -X PUT http://192.168.1.60/api/v1/apps/pushed/buildstatus \
  -H 'Content-Type: application/json' \
  -d '{"text":"OK","textColor":"#00FF00"}'
curl -s -X DELETE http://192.168.1.60/api/v1/apps/buildstatus

# dismiss the notification on screen
curl -s -X DELETE http://192.168.1.60/api/v1/notifications/active

# device state / brightness / reboot
curl -s http://192.168.1.60/api/v1/device
curl -s -X PATCH http://192.168.1.60/api/v1/settings \
  -H 'Content-Type: application/json' -d '{"brightness":204}'
curl -s -X POST http://192.168.1.60/api/v1/device/reboot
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
7. **Ulanzi TC002 exact MCU / panel** — confirm with `esptool.py flash_id`; Awtrix NG ships separate
   ESP32, ESP32-S3 and TC002 builds, so the chip decides which one to install.
8. **Awtrix NG endpoint inventory beyond the ones used here** — the OpenAPI document in the repo is
   the authority (scripts, files, secrets, OAuth, gamepad, voice, radio); this document only covers
   the text/app/settings surface the service needs.
9. **Awtrix NG `sound` variants per hardware** — melody vs MP3 file vs RTTTL vs radio depends on the
   clock; an unknown or unsupported sound shows the notification without sound rather than failing.
10. **Awtrix NG basic-auth and MQTT inventory** — settings-dependent; confirm on your unit, and note
    the MQTT prefix defaults to the device MAC.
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
    Text(ctx context.Context, msg string) error   // Pixoo: Draw/SendHttpText; Awtrix NG: POST /api/v1/notifications
    Anim(ctx context.Context, frames [][]byte) error // Pixoo: chunked SendHttpGif; Awtrix NG: pushed app with a GIF icon or draw commands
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
- **Ulanzi TC002:** flash **Awtrix NG** first — the TC002 USB installer, or the browser flasher for a
  TC001/DIY ESP32 — then pin a DHCP reservation and talk to `POST /api/v1/notifications` for text,
  `DELETE /api/v1/notifications/active` to dismiss, and `PUT /api/v1/apps/pushed/<name>` for
  persistent/rotating content. Do not reuse Awtrix 3 payloads: keys, units (`durationMs` not
  `duration`) and endpoints all changed, and unknown keys are rejected with `422`. If you need push
  state or lower latency, add MQTT `<prefix>/cmd/notify`; otherwise plain HTTP is sufficient and
  stateless.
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
