// Package pixoo drives a Divoom Pixoo-64 through the vendor's LAN ("local")
// HTTP API.
//
// The device listens on plain HTTP port 80 and takes a JSON envelope with a
// "Command" field at POST /post. It answers {"error_code":0} on success; a
// non-zero error_code means the command was rejected and the panel keeps
// showing the previous frame.
//
// Three firmware behaviours drive the shape of this driver:
//
//   - Text is an overlay on the drawing buffer, so the panel must be on its
//     custom channel and the buffer must be reset before new content. Text
//     sent while a clock face is showing is silently ignored.
//   - Animation uploads are keyed by an id the panel hands out. It must be read
//     with Draw/GetHttpGifId: Draw/ResetHttpGifId does not reset that counter,
//     and an upload carrying a stale id is accepted (error_code 0) but leaves
//     a single frozen frame on screen. Measured on a Pixoo-64: after a reset,
//     GetHttpGifId still returned the last used id, and a hardcoded PicID of 1
//     froze the panel while the returned id animated.
//   - The panel caches aggressively and stops answering after roughly 300
//     updates; a periodic Draw/ResetHttpGifId (which every write here does)
//     keeps it alive.
package pixoo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/csubj/displays/internal/device"
)

const (
	// customChannel is the Pixoo channel that shows locally pushed content.
	// Channel indices are 0=Faces, 1=Cloud, 2=Visualizer, 3=Custom; the
	// maintained client toolkit reports 3 as the channel that renders
	// Draw/SendHttpText and Draw/SendHttpGif output.
	customChannel = 3

	// maxFrames is the animation length the firmware tolerates. Longer uploads
	// have been reported to crash the panel, so refuse them here instead.
	maxFrames = 40

	// defaultFont is the medium bitmap font. Higher ids vary by firmware and
	// some crash on certain characters.
	defaultFont = 2

	// fontPixelHeight is the line height of defaultFont, used to centre the
	// text vertically.
	fontPixelHeight = 16

	// minWriteGap paces requests to the panel. Its renderer is single
	// threaded: bursts are dropped without an error, and the display has been
	// observed to freeze after ~300 consecutive pushes.
	minWriteGap = 200 * time.Millisecond
)

type Client struct {
	name    string
	baseURL string
	width   int
	height  int
	hc      *http.Client

	// mu serialises every call to the panel. The Pixoo firmware handles one
	// request at a time and drops concurrent ones, so overlapping writes show
	// up as missing frames rather than as errors.
	mu sync.Mutex

	// textID rotates so consecutive messages replace each other instead of
	// piling up in the panel's 20 text slots.
	textID atomic.Int32
	// picID is only a fallback: the id for an upload normally comes from
	// Draw/GetHttpGifId, but some firmware answers that command without a
	// PicId. In that case this counter keeps uploads from reusing an id.
	picID atomic.Int32

	// lastWrite is the start time of the most recent request, used by pace to
	// keep writes inside minWriteGap.
	lastWrite time.Time
}

// New builds a client for one Pixoo panel.
func New(cfg device.Config) (*Client, error) {
	cfg, err := cfg.Normalize()
	if err != nil {
		return nil, err
	}
	addr := cfg.Address
	if !strings.Contains(addr, ":") {
		addr += ":80"
	}
	return &Client{
		name:    cfg.Name,
		baseURL: "http://" + addr,
		width:   cfg.Width,
		height:  cfg.Height,
		hc: &http.Client{
			Timeout: cfg.Timeout(),
			Transport: &http.Transport{
				// The panel's HTTP stack is tiny and closes idle sockets
				// without warning; a reused connection then hangs until the
				// timeout. One connection per request is cheap on a LAN.
				DisableKeepAlives: true,
			},
		},
	}, nil
}

func (c *Client) Name() string      { return c.name }
func (c *Client) Kind() device.Kind { return device.KindPixoo }
func (c *Client) Size() (int, int)  { return c.width, c.height }

// response is the panel's reply envelope. error_code is normally 0, but the
// firmware also answers with a string for a malformed command, so it is kept
// raw rather than decoded into an int.
type response struct {
	ErrorCode   json.RawMessage `json:"error_code"`
	ReturnValue int             `json:"ReturnValue"`
	PicId       int             `json:"PicId"`
	SelectIndex int             `json:"SelectIndex"`
}

// errorDetail returns "" for an accepted command and otherwise the panel's own
// reason. A reply without an error_code counts as accepted: the firmware omits
// the field on some commands.
func (r response) errorDetail() string {
	raw := strings.TrimSpace(string(r.ErrorCode))
	if raw == "" || raw == "0" || raw == `"0"` {
		return ""
	}
	var s string
	if json.Unmarshal(r.ErrorCode, &s) == nil {
		return "device rejected command: " + s
	}
	return "device rejected command (error_code " + raw + ")"
}

// pace waits out minWriteGap since the previous request. Callers hold c.mu.
func (c *Client) pace(ctx context.Context) error {
	if !c.lastWrite.IsZero() {
		if wait := minWriteGap - time.Since(c.lastWrite); wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	c.lastWrite = time.Now()
	return nil
}

// post sends one command envelope and checks the panel's error code.
func (c *Client) post(ctx context.Context, payload any) error {
	return c.postInto(ctx, payload, nil)
}

// postInto sends one command envelope, checks the error code and, when out is
// not nil, decodes the reply into it.
func (c *Client) postInto(ctx context.Context, payload any, out any) error {
	if err := c.pace(ctx); err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("pixoo %s: encode: %w", c.name, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/post", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("pixoo %s: build request: %w", c.name, err)
	}
	req.Header.Set("Content-Type", "application/json")
	// The embedded server does not reliably honour keep-alive; ask for a fresh
	// connection per command (the client also disables keep-alives).
	req.Header.Set("Connection", "close")

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("pixoo %s: %w: %w", c.name, device.ErrDeviceOffline, err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("pixoo %s: read response: %w", c.name, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("pixoo %s: HTTP %d: %s", c.name, resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var r response
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("pixoo %s: decode response %q: %w", c.name, strings.TrimSpace(string(raw)), err)
	}
	if detail := r.errorDetail(); detail != "" {
		return fmt.Errorf("pixoo %s: %s", c.name, detail)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("pixoo %s: decode reply %q: %w", c.name, strings.TrimSpace(string(raw)), err)
		}
	}
	return nil
}

// selectChannel switches the panel to the custom channel. Content pushed over
// the local API only renders on that channel; if the user swipes to the clock
// face the text disappears until this runs again.
func (c *Client) selectChannel(ctx context.Context) error {
	return c.post(ctx, map[string]any{
		"Command":     "Channel/SetIndex",
		"SelectIndex": customChannel,
	})
}

// resetBuffer clears the custom channel's drawing buffer and any uploaded GIF.
func (c *Client) resetBuffer(ctx context.Context) error {
	return c.post(ctx, map[string]any{"Command": "Draw/ResetHttpGifId"})
}

// animationID asks the panel which id the next upload must carry. This is not
// optional housekeeping: the firmware keeps its own counter, Draw/ResetHttpGifId
// does not roll it back, and frames sent under an id the panel is not expecting
// are accepted but never played (the panel ends up showing one frozen frame).
func (c *Client) animationID(ctx context.Context) (int, error) {
	var r response
	if err := c.postInto(ctx, map[string]any{"Command": "Draw/GetHttpGifId"}, &r); err != nil {
		return 0, err
	}
	return r.PicId, nil
}

func alignCode(a device.Align) int {
	switch a {
	case device.AlignCenter:
		return 2
	case device.AlignRight:
		return 3
	default:
		return 1
	}
}

// scrollSpeedMS converts the driver-neutral "percent of default scroll speed"
// into the firmware's millisecond-per-step value (lower is faster). 100% maps
// to the 50 ms the vendor examples use.
func scrollSpeedMS(percent int) int {
	if percent <= 0 {
		percent = 100
	}
	ms := 5000 / percent
	if ms < 10 {
		ms = 10
	}
	if ms > 1000 {
		ms = 1000
	}
	return ms
}

// SendText draws text on the custom channel.
//
// The Pixoo has no truly static text overlay on this channel: SendHttpText
// always scrolls the string, so Scroll only documents intent here.
func (c *Client) SendText(ctx context.Context, t device.Text) error {
	if strings.TrimSpace(t.Text) == "" {
		return c.Clear(ctx)
	}
	r, g, b, err := device.ParseColor(defaultColor(t.Color))
	if err != nil {
		return err
	}
	color := fmt.Sprintf("#%02X%02X%02X", r, g, b)

	font := t.Font
	if font <= 0 {
		font = defaultFont
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.selectChannel(ctx); err != nil {
		return err
	}
	if err := c.resetBuffer(ctx); err != nil {
		return err
	}

	id := int(c.textID.Add(1))
	return c.post(ctx, struct {
		Command    string `json:"Command"`
		TextID     int    `json:"TextId"`
		X          int    `json:"x"`
		Y          int    `json:"y"`
		Dir        int    `json:"dir"`
		Font       int    `json:"font"`
		TextWidth  int    `json:"TextWidth"`
		Speed      int    `json:"speed"`
		TextString string `json:"TextString"`
		Color      string `json:"color"`
		Align      int    `json:"align"`
	}{
		Command:    "Draw/SendHttpText",
		TextID:     id,
		X:          0,
		Y:          (c.height - fontPixelHeight) / 2,
		Dir:        0, // 0 = scroll left; only left-scrolling is reliable
		Font:       font,
		TextWidth:  c.width,
		Speed:      scrollSpeedMS(t.Speed),
		TextString: t.Text,
		Color:      color,
		Align:      alignCode(t.Align),
	})
}

// Clear blanks the custom channel: it drops the text overlay and resets the
// drawing buffer so a stuck frame does not survive.
func (c *Client) Clear(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.selectChannel(ctx); err != nil {
		return err
	}
	if err := c.post(ctx, map[string]any{"Command": "Draw/ClearHttpText"}); err != nil {
		return err
	}
	return c.resetBuffer(ctx)
}

// SetBrightness sets the panel backlight, 0-100.
func (c *Client) SetBrightness(ctx context.Context, percent int) error {
	if percent < 0 || percent > 100 {
		return fmt.Errorf("pixoo %s: brightness %d out of range 0-100", c.name, percent)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.post(ctx, map[string]any{
		"Command":    "Channel/SetBrightness",
		"Brightness": percent,
	})
}

// Probe asks for the current channel index, which is a read-only command and
// also proves the peer on this IP speaks the Divoom API.
func (c *Client) Probe(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.post(ctx, map[string]any{"Command": "Channel/GetIndex"})
}

// SendFrames uploads an animation frame by frame. Each frame must be raw RGB24
// (Width*Height*3 bytes). The panel plays the animation once the last frame of
// the id it handed out has arrived, and loops it until the next write.
//
// The upload id comes from the panel (Draw/GetHttpGifId) after the buffer reset;
// see animationID for why a client-side counter is not enough. Frames of one
// animation must share that id: an upload whose PicID changes per frame is
// treated as a series of one-frame animations, which plays through once and
// then stops instead of looping.
func (c *Client) SendFrames(ctx context.Context, frames []device.Frame, frameDelayMS int) error {
	if len(frames) == 0 {
		return c.Clear(ctx)
	}
	if len(frames) > maxFrames {
		return fmt.Errorf("pixoo %s: %d frames exceeds the firmware limit of %d",
			c.name, len(frames), maxFrames)
	}
	for i, f := range frames {
		if f.Width != c.width || f.Height != c.height {
			return fmt.Errorf("pixoo %s: frame %d is %dx%d, panel is %dx%d",
				c.name, i, f.Width, f.Height, c.width, c.height)
		}
		if len(f.Pixels) != f.Width*f.Height*3 {
			return fmt.Errorf("pixoo %s: frame %d has %d bytes, want %d (RGB24)",
				c.name, i, len(f.Pixels), f.Width*f.Height*3)
		}
	}

	if frameDelayMS <= 0 {
		frameDelayMS = 100
	}
	if frameDelayMS > 1000 {
		frameDelayMS = 1000
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.selectChannel(ctx); err != nil {
		return err
	}
	if err := c.resetBuffer(ctx); err != nil {
		return err
	}

	picID, err := c.animationID(ctx)
	if err != nil {
		return fmt.Errorf("pixoo %s: read animation id: %w", c.name, err)
	}
	if picID == 0 {
		// Pixoo-64 II firmware acknowledges Draw/GetHttpGifId without a PicId
		// (see the maintained HA integration). Fall back to a local counter so
		// consecutive animations still carry distinct ids.
		picID = int(c.picID.Add(1))
	}
	for i, f := range frames {
		payload := struct {
			Command   string `json:"Command"`
			PicNum    int    `json:"PicNum"`
			PicWidth  int    `json:"PicWidth"`
			PicOffset int    `json:"PicOffset"`
			PicID     int    `json:"PicID"`
			PicSpeed  int    `json:"PicSpeed"`
			PicData   string `json:"PicData"`
		}{
			Command:   "Draw/SendHttpGif",
			PicNum:    len(frames),
			PicWidth:  c.width,
			PicOffset: i,
			PicID:     picID,
			PicSpeed:  frameDelayMS,
			PicData:   base64.StdEncoding.EncodeToString(f.Pixels),
		}
		if err := c.post(ctx, payload); err != nil {
			return fmt.Errorf("pixoo %s: frame %d/%d: %w", c.name, i+1, len(frames), err)
		}
	}
	return nil
}

// PlayGIF asks the panel to download a GIF and loop it. Unlike SendFrames there
// is no frame ceiling and no upload pacing, because the panel fetches the file
// itself; that makes this the only path that renders a real GIF on this
// firmware.
//
// The command is acknowledged before the download happens: the panel answers
// {"error_code":0} even when the URL is unreachable, so success here means
// "accepted", not "playing". To prove delivery, serve the file yourself and
// watch the access log for a request from the panel's address.
func (c *Client) PlayGIF(ctx context.Context, g device.GIF) error {
	u, err := url.Parse(g.URL)
	if err != nil {
		return fmt.Errorf("pixoo %s: gif url %q: %w", c.name, g.URL, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("pixoo %s: gif url %q must be an absolute http(s) URL", c.name, g.URL)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// PlayTFGif drives the display itself, but selecting the custom channel
	// first keeps the result visible if someone swiped to a clock face.
	if err := c.selectChannel(ctx); err != nil {
		return err
	}
	return c.post(ctx, struct {
		Command  string `json:"Command"`
		FileType int    `json:"FileType"`
		FileName string `json:"FileName"`
	}{
		Command:  "Device/PlayTFGif",
		FileType: 2, // 2 = URL; 0 = file on the SD card, 1 = directory of files
		FileName: g.URL,
	})
}

func defaultColor(s string) string {
	if s == "" {
		return "#FFFFFF"
	}
	return s
}

// compile-time checks
var (
	_ device.Device    = (*Client)(nil)
	_ device.Framer    = (*Client)(nil)
	_ device.GIFPlayer = (*Client)(nil)
)

// MaxFrames is the animation length the firmware tolerates.
func (c *Client) MaxFrames() int { return maxFrames }
