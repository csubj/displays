# Divoom Pixoo-64

The Pixoo-64 runs Divoom's stock firmware. It has no supported way to flash
anything else, but it does expose the vendor's local HTTP API on port 80
(`POST /post` with a JSON `Command` envelope), which is what the `pixoo` driver
uses. No account, cloud round-trip or token is needed for text, brightness,
frame upload or a GIF URL.

## Pairing

1. Install the official Divoom app and pair the panel over Bluetooth.
2. Add the device to your 2.4 GHz WiFi network from the app. The panel only
   joins 2.4 GHz.
3. The app shows the panel's IP under device info; it is also visible in the
   router's client list.
4. Give it a **static IP or DHCP reservation** on your router. Every deployment
   manifest refers to this address, and the driver never discovers the panel.
5. Confirm it answers before pointing `displayd` at it:

   ```bash
   curl -sS -X POST http://<ip>/post \
     -d '{"Command":"Channel/GetIndex"}'
   ```

Content pushed this way only renders on the panel's **custom channel**
(index 3); the driver selects it before every write. If someone swipes the
panel to a clock face, the next write brings the custom channel back.

## Why the address is pinned

Divoom's cloud endpoint `Device/ReturnSameLANDevice` is the only discovery
mechanism the vendor exposes, and it matches on the *caller's* public IP. A pod
egressing through a different NAT than the phone used at pairing time gets an
empty list even though the panel is reachable — another reason to pin the
address rather than discover it.

## Behaviour worth knowing

- **Writes are paced.** The panel's renderer is single-threaded and drops
  bursts without an error, and has been observed to freeze after roughly 300
  consecutive pushes. The driver keeps at least 200 ms between commands and
  resets the drawing buffer before each write. A 40-frame animation therefore
  takes ~8 s to upload.
- **Animation uploads are keyed by an id the panel owns.** Read it with
  `Draw/GetHttpGifId` after the reset; `Draw/ResetHttpGifId` does not reset the
  counter, and frames sent under an id the panel is not expecting are accepted
  but never played. Measured on the house panel: a hardcoded `PicID: 1` left one
  frozen frame, while the id returned by `Draw/GetHttpGifId` looped. Sending a
  fresh id per frame (`PicNum: 1`, incrementing `PicID`, as one popular library
  does) plays each frame once and then stops.
- **There is no static text overlay.** `Draw/SendHttpText` always scrolls left,
  so `scroll: false` only documents intent. Anything longer than 64 px keeps
  scrolling until it has passed.
- **The panel ignores text while it shows a clock face.** Selecting the custom
  channel first is what makes text appear.
- **A GIF URL is the reliable path for a real animation.** `Device/PlayTFGif`
  with `FileType: 2` hands the panel a URL to download and loop — no frame
  ceiling, no upload pacing — but it returns `error_code: 0` even when the
  download fails, so delivery has to be confirmed out of band (the panel's fetch
  shows up in the file host's access log).
- **The upload ceiling is 40 frames.** More than that and the panel stops
  answering; the driver rejects the request instead.
- **QR codes go through the frame path.** There is no QR command on the local
  API, so the symbol is rasterised at one LED per module and uploaded as a
  single frame. That mapping is deliberate: two LEDs per module puts the centre
  of each module on the dark gap between the LEDs, and ZXing-based scanners stop
  reading the symbol. Light modules are lit and dark modules are off — inverted
  symbols (lit modules on a dark background) are rejected. The weather idle loop
  repaints the panel once its hold expires, so a QR code that should stay up for
  guests needs a hold longer than `weather_idle.hold_minutes`; the `/qr` route
  takes `duration_seconds` for exactly that.
