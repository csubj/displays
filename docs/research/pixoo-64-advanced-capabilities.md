# Divoom Pixoo-64 — capabilities beyond GIF playback

Research question: the house panel currently plays GIFs (`Draw/SendHttpGif` frames or
`Device/PlayTFGif` URLs). What else can the stock firmware do over the LAN, and what would that
enable for `displayd`?

This complements [display-devices-apis.md](display-devices-apis.md) (pairing, transport, the
animation upload path) and [../devices/pixoo-64.md](../devices/pixoo-64.md) (measured behaviour of
the house panel). Facts already recorded there are not repeated.

**Method.** Divoom's doc site is a ShowDoc JavaScript app. Its pages were read as raw Markdown
through ShowDoc's own JSON API, not from rendered HTML:

```bash
curl -s https://docin.divoom-gz.com/server/index.php?s=/api/page/info -d page_id=61
```

There are two copies of the vendor doc. The old one (`doc.divoom-gz.com`, item 12) now says it
"has been migrated to http://docin.divoom-gz.com/web/#/5/23". The current one (`docin`, item 5)
adds four Pixoo-64 commands and per-hardware routing. Citations below use the current page as
`[docin N]`, which means `https://docin.divoom-gz.com/web/#/5/N`. Two official Divoom repositories
were also read, pinned to the commits retrieved on 2026-12-07:

- `[sdk]` [DivoomDevelop/divoom-wifi-python](https://github.com/DivoomDevelop/divoom-wifi-python)
  @ `58fbbc2`. This is the official Python SDK; its docs record what the firmware maintainer
  confirmed and what passed read-only tests on real devices.
- `[mcp]` [DivoomDevelop/mcp-divoom-lan](https://github.com/DivoomDevelop/mcp-divoom-lan) @
  `9663f94`, specifically `resources/pixoo64/guide.md`. It was written against the Hardware 96
  firmware *source* (`net/src/divoom_drawing_json.c` and others), so it states limits the doc omits.

Issue trackers of community libraries are cited only for **observed behaviour**, and are labelled
that way.

| Mark | Meaning |
| --- | --- |
| ✅ | Stated by a first-party source cited (vendor doc, official SDK, official MCP server). |
| 🔬 | Observed on this house panel or by the cloud service for this panel during this research (read-only). |
| ⚠ | Not confirmed against a first-party source, or the sources disagree. A one-line check follows. Do not rely on it until checked. |

No command was sent to the panel during this research. The only calls made were read-only calls to
Divoom's cloud.

---

## 0. Things that change what we already assume

1. **The house panel is Hardware 92.** 🔬 `POST https://app.divoom-gz.com/Device/ReturnSameLANDevice`
   returns `{"DeviceName":"Pixoo64","DeviceId":300459895,"DevicePrivateIP":"192.168.1.225","Hardware":92}`.
   The `Hardware` field is not in the doc's example response, but the SDK notes the live service
   sends it ✅ ([sdk] `docs/PROTOCOL.md`). This matters because routing depends on it:
   - Hardware 90/92 → `POST http://IP:80/post`, success = `error_code:0`.
   - Hardware 96 → `POST http://IP:9000/divoom_api`, success = `ReturnCode:0`, and no native
     `Draw/CommandList`.
   ✅ ([docin 29] and every other LAN page; [mcp] guide, "版本与路由" table.) The driver's hardcoded
   `:80/post` is right for this panel. A replacement panel bought today could be a 96 and would
   need the other route.
2. **A LAN token may become mandatory.** The common command-format page now shows a
   `"DeviceToken":123456` field in the envelope ✅ [docin 24]. The SDK states that "only hardware
   90, 92 and 400 requires a LAN token", as "confirmed by the firmware maintainer", and the SDK
   injects `DeviceToken` for Pixoo-64 90/92 ✅ ([sdk] `docs/PROTOCOL.md`, `README.md` L44, L85).
   Neither the docs nor the SDK say where the token comes from (probably the app). The house panel
   currently answers without one (🔬, documented in `devices/pixoo-64.md`), so treat this as a
   firmware-upgrade risk: if commands start returning `{"error_code":"DeviceToken is err"}` (the
   string TimeGate 400 returns, [sdk] `docs/LAN_CHECKS.md`), this is why.
3. **`PlayTFGif` is documented for URLs only now.** The old doc listed `FileType` 0 (TF-card file)
   and 1 (TF-card folder). The current page says `2:play net file; other is err` ✅ [docin 54].
   `displayd` only uses `FileType` 2, so nothing changes for us.
4. **Up to 59 frames, not 40, per the vendor.** `Draw/SendHttpGif` `PicNum` must be "smaller than
   60" ✅ [docin 57], and the official MCP accepts 1–59 frames ✅ [mcp]. Our 40-frame ceiling is a
   measured limit for *this* panel (see `devices/pixoo-64.md`). Community users report a lower
   practical cap: the Home Assistant integration's maintainers say the pixel push "caps at 32
   frames" and shows a loading screen while it sends (observed behaviour,
   [gickowtf/pixoo-homeassistant#158](https://github.com/gickowtf/pixoo-homeassistant/pull/158)).
   Keep our measured limit.

---

## 1. Full LAN command catalogue (Pixoo-64, Hardware 90/92)

Every LAN command uses the existing envelope `POST /post {"Command": "...", ...}`. "Since" is the
firmware version the vendor names, where it names one (it is not the Hardware number; [mcp] warns
not to compare the two).

### 1.1 Channels and clock faces

| Command | Params | Effect | Source |
| --- | --- | --- | --- |
| `Channel/SetIndex` | `SelectIndex` 0–4 | 0 Faces, 1 Cloud, 2 Visualizer, 3 Custom, **4 black screen** | ✅ [docin 31] |
| `Channel/GetIndex` | — | `{"SelectIndex":n}` | ✅ [docin 35] |
| `Channel/SetClockSelectId` | `ClockId` | Switch to the Faces channel and show clock face `ClockId` | ✅ [docin 29] |
| `Channel/GetClockInfo` | — | `{"ClockId":12,"Brightness":100}` | ✅ [docin 30] |
| `Channel/SetCustomPageIndex` | `CustomPageIndex` 0–2 | Show one of the three app-defined custom pages | ✅ [docin 32] |
| `Channel/SetEqPosition` | `EqPosition` (from 0) | Visualizer channel, pick the visualizer style | ✅ [docin 33] |
| `Channel/CloudIndex` | `Index` 0–3 | Cloud channel: 0 recommended gallery, 1 favourites, 2 subscribed artists, 3 album | ✅ [docin 34] ⚠ see below |
| `Channel/SetSubscribeGalleryTime` | `SingleGalleyTime` (s), optional `GalleryShowTimeFlag` 0/1 | Per-animation time in the gallery, and whether to overlay the time | ✅ [docin 137], [docin 355]; [sdk] merges the two pages |

⚠ The Cloud page names the command `Channel/CloudIndex`, but the command-format page's example
uses `Channel/SetCloudIndex` ([docin 24]). Check which one works:
`curl -sX POST http://192.168.1.225/post -d '{"Command":"Channel/SetCloudIndex","Index":1}'`
(and the same with `Channel/CloudIndex`), then read back `Channel/GetIndex`.

**Clock-face catalogue (cloud, no auth).** `POST https://app.divoom-gz.com/Channel/GetDialType`
lists categories, and `Channel/GetDialList {"DialType":"...","Page":n}` lists `ClockId`/`Name`, 30
per page ✅ [docin 27], [docin 28]. 🔬 Live today: about 30 categories (`Normal`, `Social`,
`financial`, `Nature&Weather`, `TOOLS`, `Sport`, `Game`, `Music Reactive`, `Custom`, …), and
`Normal` has `TotalNum:136` faces (for example `10` Classic Digital Clock, `830` Digital dial 1,
`831` Pointer dial 1).
The "Social" faces (YouTube/Twitch/Bilibili counters, [docin 28] example) and the **DIY Net Data
Clock** read a JSON URL that you configure ✅ [docin 145]. The `DataParsingRules` string
(`obj,obj,n:field` / `s:field`) chooses a number or string from that JSON. The doc describes these
rules for faces configured *in the app*. It documents no LAN command that sets the URL or the
rules.

### 1.2 Drawing on the custom channel

| Command | Params | Effect | Source |
| --- | --- | --- | --- |
| `Draw/SendHttpGif` (+`GetHttpGifId`, `ResetHttpGifId`) | known | Frame upload, already in use | ✅ [docin 55–57] |
| `Draw/SendHttpText` | `TextId` <20, `x`, `y`, `dir` 0/1, `font` 0–7, `TextWidth` 16–64, `TextString` <512 B, `speed` ms/step, `color` `#RRGGBB`, `align` 1/2/3 | One line of text, fixed 16 px high, drawn over the current animation, using the 8 "animation" fonts | ✅ [docin 58]; ranges from [mcp] |
| `Draw/ClearHttpText` | — | Remove **all** text *and item-list* overlays | ✅ [docin 59]; "文字和元素叠加层" [mcp] |
| **`Draw/SendHttpItemList`** | `ItemList[]` (below) | Up to 40 positioned overlays, which can be live clock/date/weather fields, static text, or text fetched from a URL | ✅ [docin 61] |
| `Draw/CommandList` | `CommandList[]` of normal command objects | Run a batch in one HTTP request (since 90102) | ✅ [docin 66] |
| `Draw/UseHTTPCommandSource` | `CommandUrl` | The panel downloads a JSON command array from the URL and runs it (since 90102) | ✅ [docin 67] |

The old doc also listed `LcdId` 0–4 for `SendHttpText`. The current doc drops it, because it is for
the multi-screen TimeGate ✅ (diff of [docin 58] against old page 219).

#### `Draw/SendHttpItemList` — the important one

Each item is ✅ [docin 61]:

| Field | Meaning |
| --- | --- |
| `TextId` | 0–39. Sending the same id replaces that item. No duplicate ids in one request ([mcp]). |
| `type` | What to draw (table below) |
| `x`, `y`, `TextWidth`, `Textheight` | Box on the 64×64 canvas, which must fit inside it ([mcp]) |
| `font` | A **font id from the cloud font list** (not the 0–7 text fonts) |
| `dir`, `speed` | Scroll direction and ms/step, used only when the text overflows and the font scrolls |
| `color` | `#RRGGBB` |
| `align` | 1 left, 2 centre, 3 right |
| `TextString` | Literal text (type 22) or a URL (type 23), <512 B. A device URL must be <256 B and `http://` only, because TLS download is off in the firmware ([mcp]). |
| `update_time` | Seconds between URL fetches for type 23. Range 1–86400, default 60 ([mcp]). |

`type` values (firmware enum `DIVOOM_DISP_CUSTOM_DIAL_SUPPORT_*`) ✅ [docin 61]:

| type | Draws | type | Draws |
| --- | --- | --- | --- |
| 1 / 2 / 3 | second / minute / hour | 4 | AM/PM |
| 5 | HH:MM | 6 | HH:MM:SS |
| 7 / 8 / 9 | year / day / month | 10 | month-year |
| 11 | English month + day | 12 | day:month:year |
| 13 / 14 / 15 | weekday `MO` / `MON` / `MONDAY` | 16 | `JAN`… |
| 17 | current temperature | 18 / 19 | today's max / min temperature |
| 20 | weather word | 21 | noise-meter value |
| **22** | static UTF-8 text (`TextString`) | **23** | text from `GET TextString`, which must answer `{"DispData":"..."}`, refreshed every `update_time` s |

What this means:
- The panel draws **live fields itself**: clock types 1–16 come from its own RTC, and weather types
  17–20 come from its own weather fetch, configured by `Sys/LogAndLat` (§1.3). These update with no
  further LAN traffic.
- **Type 22 gives static, positioned text** that does not scroll when it fits its box and uses a
  `type:1` (non-scrolling) font. That fixes the "no static text overlay" limitation in
  `devices/pixoo-64.md`, which was true only of `SendHttpText`.
- **Type 23 makes the panel pull text from a URL.** It is the only documented way for the panel to
  refresh content without us pushing.
- Items are overlays. The vendor says to "run after Send animation" ✅ [docin 61]. [mcp] sends a
  solid 64×64 frame first when it wants a plain background.

⚠ Whether item-list overlays persist when the background animation is replaced (a new
`SendHttpGif`), and whether they draw on top of `PlayTFGif` URL playback, is not documented. Check:
send an ItemList, then `Device/PlayTFGif` a URL, and look at the panel.

**Fonts.** `POST https://app.divoom-gz.com/Device/GetTimeDialFontList` ✅ [docin 60]. 🔬 With an
empty body it returns `ReturnCode:0` and an **empty** list. With `{"DeviceId":300459895}` it
returns **318 fonts** (the SDK found the same for TimeFrame: it needs `DeviceId` ✅ [sdk]
`docs/PROTOCOL.md`; [mcp] warns that an empty list is not a local font inventory). Each font has
`id`, `width`, `high`, `charset`, and `type`. `type` 0 can scroll and covers full text. `type` 1
cannot scroll and is usually a small digit or glyph set. There are 10 `type:0` fonts:

| id | cell | name |
| --- | --- | --- |
| 2 | 16×16 | 8pt standard font |
| 4 | 14×14 | 10pt standard font |
| 32 | 16×16 | 16pt font, Source Sans Pro |
| 52 | 13×13 | 12pt standard font |
| 58 | 12×12 | 12pt standard font2 |
| 62 | 16×16 | 16pt standard font |
| 158 | 16×16 | 13pt standard font |
| 186 | 16×16 | 14pt standard font |
| 190 | 16×16 | 11pt standard font |
| 590 | 16×16 | Tahoma16 |

Small `type:1` fonts are useful for dense dashboards. Examples: `18` is 3×5 with
`0-9km-/:%cfA…`, `26` is 7×7 uppercase plus digits, `80` is 5×7 upper- and lowercase, `48` is 7×9
letters plus digits, and `106`/`128` are 11×23 and 11×22 big digits 🔬. Each font's `charset`
limits what it can draw, so check it against the text first ([mcp]).

### 1.3 Device and system settings

| Command | Params | Notes | Source |
| --- | --- | --- | --- |
| `Channel/SetBrightness` | 0–100 | already used | ✅ [docin 36] |
| `Channel/GetAllConf` | — | Brightness, RotationFlag/ClockTime/GalleryTime (faces↔gallery rotation), SingleGalleyTime, PowerOnChannelId, GalleryShowTimeFlag, CurClockId, Time24Flag, TemperatureMode, GyrateAngle, MirrorFlag, **LightSwitch** (screen on/off) | ✅ [docin 37] |
| `Channel/OnOffScreen` | `OnOff` 1/0 | Screen on/off (keeps the network up) | ✅ [docin 41] |
| `Sys/LogAndLat` | `Longitude`, `Latitude` (strings) | Location for the panel's own weather; data "comes from openweathermap.org" | ✅ [docin 38] |
| `Device/GetWeatherInfo` | — | `Weather` (word), `CurTemp`, `MinTemp`, `MaxTemp`, `Pressure`, `Humidity`, `Visibility`, `WindSpeed` | ✅ [docin 49] |
| `Sys/TimeZone` | `TimeZoneValue` e.g. `"GMT-5"` | | ✅ [docin 39] |
| `Device/SetUTC` | `Utc` epoch seconds | | ✅ [docin 40] |
| `Device/GetDeviceTime` | — | `UTCTime`, `LocalTime` (since 90107) | ✅ [docin 42] |
| `Device/SetDisTempMode` | `Mode` 0 °C / 1 °F | **not saved** across power-off | ✅ [docin 43] |
| `Device/SetScreenRotationAngle` | `Mode` 0/1/2/3 = 0/90/180/270° | not saved | ✅ [docin 44] |
| `Device/SetMirrorMode` | `Mode` 0/1 | not saved | ✅ [docin 45] |
| `Device/SetTime24Flag` | `Mode` 1 = 24 h, 0 = 12 h | not saved | ✅ [docin 46] |
| `Device/SetHighLightMode` | `Mode` 0/1 | "high light" (extra brightness) mode, not saved | ✅ [docin 47] |
| `Device/SetWhiteBalance` | `RValue`/`GValue`/`BValue` 0–100 | colour calibration, not saved | ✅ [docin 48] |
| `Device/SysReboot` | — | Reboot. The page lists no response schema, so the call may drop the connection. | ✅ [docin 26]; [sdk] `docs/PROTOCOL.md` |

The settings marked "not saved" go back to their defaults after a power cut. If `displayd` depends
on one (for example 24 h time, or rotation), it must re-apply it whenever the panel comes back.

### 1.4 Built-in tools

| Command | Params | Source |
| --- | --- | --- |
| `Tools/SetTimer` | `Minute`, `Second`, `Status` 1 start / 0 stop | ✅ [docin 50] |
| `Tools/SetStopWatch` | `Status` 2 reset / 1 start / 0 stop | ✅ [docin 51] |
| `Tools/SetScoreBoard` | `BlueScore`, `RedScore` 0–999 | ✅ [docin 52] |
| `Tools/SetNoiseStatus` | `NoiseStatus` 1/0 | Noise meter from the built-in mic. Its value is also ItemList type 21. ✅ [docin 53] |
| `Device/PlayBuzzer` | `ActiveTimeInCycle`, `OffTimeInCycle`, `PlayTotalTime` (ms) | Beep pattern (since 90109) ✅ [docin 62] |

⚠ The docs do not say whether the tool screens take over the display (as the app's tool pages do)
or which channel they need. Check:
`curl -sX POST http://192.168.1.225/post -d '{"Command":"Tools/SetScoreBoard","BlueScore":3,"RedScore":1}'`
and then `Channel/GetIndex`.

### 1.5 Animation sources other than our frames

| Command | Params | Effect | Source |
| --- | --- | --- | --- |
| `Device/PlayTFGif` | `FileType` 2, `FileName` URL | already used. GIF must be 16/32/64 px square (since 90096). | ✅ [docin 54] |
| `Device/SaveTFGif` | `NetName` URL, `LocalName` path | **Download a GIF to the panel's own storage** | ✅ [docin 356] |
| `Device/PlaySomeFrameGif` | `FileName` local path, `FrameId` | Show **one frame** of a stored GIF | ✅ [docin 357] |
| `Draw/SendRemote` | `FileId` | Play a gallery item from Divoom's cloud | ✅ [docin 63] |
| (cloud) `Device/GetImgUploadList`, `Device/GetImgLikeList` | `DeviceId`, `DeviceMac`, `Page` | List the account's uploaded or liked `FileId`s | ✅ [docin 64], [docin 65] |

`SaveTFGif` + `PlaySomeFrameGif` together offer a **sprite sheet**: cache an N-frame GIF on the
panel once, then pick frames by index with one small command each. ⚠ The docs give no capacity,
persistence, path rules or a delete command for this storage, and these are not in the SDK's
read-only checks. Check with a throwaway path:
`curl -sX POST http://192.168.1.225/post -d '{"Command":"Device/SaveTFGif","NetName":"http://<host>/x.gif","LocalName":"displayd/x.gif"}'`
then `{"Command":"Device/PlaySomeFrameGif","FileName":"displayd/x.gif","FrameId":0}`.

### 1.6 Batching and pulling commands from a URL

- `Draw/CommandList` sends one request with many commands ✅ [docin 66]. The official MCP allows
  1–40 commands per list and no nesting. Its whitelist is ItemList, Text, ClearText, ResetGifId,
  SendHttpGif, SetBrightness, OnOffScreen, SetIndex and PlayTFGif ✅ [mcp]. A single overall
  `error_code:0` "cannot prove each item's displayed effect, and has no rollback" ✅ [mcp].
  ⚠ The docs do not say whether a batch is subject to the ~200 ms pacing that we measured for
  separate requests. Test it with a batch containing `SetIndex` + `SendHttpItemList`.
- `Draw/UseHTTPCommandSource {"CommandUrl": ...}` has the panel fetch a JSON command array and run
  it ✅ [docin 67]. The vendor's sample file `http://f.divoom-gz.com/all_command.txt` returned an
  empty body when fetched 🔬. ⚠ Undocumented: whether the panel fetches once or keeps polling, and
  whether the file is a bare array or `{"CommandList":[...]}`. Serve a test file and watch the
  file server's access log.

---

## 2. Animation limits

| Limit | Value | Source |
| --- | --- | --- |
| Frames per `SendHttpGif` animation | <60 (vendor); 1–59 ([mcp]); measured 40 on the house panel; about 32 observed by HA users | ✅ [docin 57]; [mcp]; `devices/pixoo-64.md`; observed, [pixoo-homeassistant#158](https://github.com/gickowtf/pixoo-homeassistant/pull/158) |
| Frame size | `PicWidth` 16, 32 or 64; payload exactly `w*w*3` bytes RGB888, row-major | ✅ [docin 57]; [mcp] |
| Frame speed | `PicSpeed` in ms; one speed for the whole animation; no documented min or max | ✅ [docin 57] |
| `PlayTFGif` / `SaveTFGif` | square 16/32/64 GIFs; `http://` only | ✅ [docin 54], [docin 356]; [mcp] |
| `PlayTFGif` frame count | none documented. HA tested a 60-frame, 12 s loop for hours. | observed, [#158](https://github.com/gickowtf/pixoo-homeassistant/pull/158) |

GIF encoding advice from the Home Assistant integration, tested on a Pixoo-64 (observed behaviour,
[#158](https://github.com/gickowtf/pixoo-homeassistant/pull/158)):
- Encode as an **opaque delta GIF**: a full first frame, then later frames cropped to the changed
  area, `disposal=1`, no transparency, one global palette, and one delay for all frames.
- Full-canvas `disposal=2` frames blink visibly.
- Transparent pixels show as white specks.
- Re-playing full-canvas files sometimes left the previous animation playing alongside the new one.
- The panel would not fetch a URL of about 300 characters (consistent with [mcp]'s 256-byte limit).
- Switching from a stock clock face to a hosted GIF briefly flashes the Cloud channel.

Also observed: the first frame of uploaded GIFs shows slightly off colours
([4ch1m/pixoo-rest#3](https://github.com/4ch1m/pixoo-rest/issues/3)), and pixel pushes leave parts
of the previous image visible
([SomethingWithComputers/pixoo README](https://github.com/SomethingWithComputers/pixoo#previous-bufferimage-is-still-partially-visible)).

---

## 3. Events, push and audio

- **No push from the device.** Every documented LAN command is request/response on `/post`. There
  is no webhook, MQTT or event subscription in the Pixoo-64 section ✅ ([docin 23–67], whole
  section). `Device/SysReboot` was documented as MQTT on the old site (old page 610), but that is
  Divoom's *cloud* MQTT and the current page lists it as a POST ✅ [docin 26]. The panel's only
  outbound traffic that we can control is a **pull**: ItemList type 23 URLs, `UseHTTPCommandSource`,
  and GIF URLs. To learn the panel's state, poll `Channel/GetIndex`, `Channel/GetAllConf`,
  `Channel/GetClockInfo`, `Device/GetDeviceTime` or `Device/GetWeatherInfo`.
- **Audio.** The LAN API exposes only the **buzzer** (`Device/PlayBuzzer`) and the **microphone**
  (as the noise meter and the music-reactive Visualizer channel) ✅ [docin 33], [docin 53],
  [docin 62]. Divoom's Bluetooth protocol section (music, alarms, sleep, games, drawing pads) covers
  the Tivoo/Timebox/Pixoo *Bluetooth* devices and is a separate binary protocol
  ([docin 146] onwards). Nothing in it applies to the WiFi Pixoo-64 LAN API, so a cluster pod cannot
  reach it.

---

## 4. Stability and firmware quirks

Issue trackers count here as primary evidence of what users observed. They do not establish a
cause.

- **The panel freezes under sustained pushing.** The pixoo library's README reports that after
  "+/- 300" screen updates the display stops responding
  ([README](https://github.com/SomethingWithComputers/pixoo#after-updating-the-screen---300-times-the-display-stops-responding)).
  The library's workaround is to reset the GIF id counter every 32 frames
  (`refresh_connection_automatically`, same README, "Stability increase"). A HA user reports random
  freezes during 10–15 s page rotation: ping still answers, port 80 does not, and only a power cycle
  recovers it
  ([gickowtf/pixoo-homeassistant#153](https://github.com/gickowtf/pixoo-homeassistant/issues/153)).
  HA's fix for animated pages was to switch to hosted `PlayTFGif` (#158). This matches our existing
  advice to use GIF URLs.
- **`TextScrollDirection.RIGHT` reverses the string** for most fonts (observed,
  [pixoo README](https://github.com/SomethingWithComputers/pixoo#textscrolldirectionright-seems-to-invert-the-string)).
  Only use `dir:0`.
- **A success reply is not proof of display.** Divoom's own SDK and MCP both say that a success
  acknowledgement can arrive before the visible work happens, or without it, and that a write
  timeout leaves the outcome uncertain ✅ ([sdk] `docs/PROTOCOL.md` "Results and errors"; [mcp]).
  This matches our `PlayTFGif` observation in `devices/pixoo-64.md`.
- **Do not send operations to one panel in parallel.** The official MCP queues all operations per
  host so that frame uploads never interleave, and it never retries ✅ [mcp].

---

## 5. Ideas for displayd

Each idea lists the commands it depends on. ⚠ items depend on a check in §1 first.

1. **Static dashboard on top of art.** Send one background frame (`SendHttpGif`, 1 frame), then one
   `Draw/SendHttpItemList` with positioned items, for example HH:MM (type 5) top-left, weekday
   (type 14) top-right, current temperature (type 17) and weather word (type 20) along the bottom,
   using small `type:1` fonts. The panel then updates the clock and weather itself, with **no
   further pushes**. This avoids the freeze risk entirely. It needs `Sys/LogAndLat` once.
   (Weather comes from OpenWeatherMap via Divoom rather than our Open-Meteo, so treat it as a
   convenience, not the source of truth.)
2. **Pull-mode bus board.** Use ItemList type 23 pointing at a small `displayd` endpoint that
   returns `{"DispData":"14 · 3 min"}`, with `update_time` 30–60 s. The panel polls us. One push
   sets it up, and countdown text stays live after that. Constraints: `http://`, a URL under
   256 bytes, and in-cluster reachability from the panel's VLAN. `UseHTTPCommandSource` is the
   heavier version of the same idea, where we serve whole command batches. ⚠ polling behaviour.
3. **Native clock faces as an idle mode.** `Channel/SetClockSelectId` with a `ClockId` from
   `GetDialList` (for example 10 or 830) is an alternative or companion to the weather idle loop,
   and costs no frame pushes. `Channel/GetClockInfo` can confirm the face.
4. **Night mode / schedule.** Use `Channel/OnOffScreen 0/1`, or `Channel/SetIndex 4` (black screen),
   plus `Channel/SetBrightness` on a schedule. Read the current state back with
   `Channel/GetAllConf.LightSwitch`.
5. **Alerts.** `Device/PlayBuzzer` (pattern in ms) followed by a static ItemList message (type 22)
   for doorbell, laundry or leaving-now alerts. Wrap the pair in one `Draw/CommandList` so they
   arrive together.
6. **Kitchen timer / scoreboard / noise meter** as `/timer`, `/score` and `/noise` routes on
   `Tools/*`. They cost one command each and the panel renders them. ⚠ check which channel they
   display on.
7. **Cached sprites.** `Device/SaveTFGif` a set of icons or a digit-strip GIF once at startup, then
   `Device/PlaySomeFrameGif` frame N for instant state changes, with no 200 ms × frames upload.
   ⚠ storage behaviour.
8. **Fewer round trips.** Replace the per-write `Channel/SetIndex` + payload pair with one
   `Draw/CommandList`. ⚠ pacing within a batch.
9. **Resilience.** On reconnect, re-apply the settings that are not saved across power-off
   (24 h flag, °C/°F, rotation, white balance). Detect panel reboots by polling
   `Device/GetDeviceTime`.
10. **Health and recovery.** Poll `Channel/GetIndex` cheaply as a liveness probe. If the HTTP API
    wedges (§4), `Device/SysReboot` will not help, because the API itself is down. Recovery needs
    a smart plug.
