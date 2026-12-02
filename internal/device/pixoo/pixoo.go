// Package pixoo drives a Divoom Pixoo-64 through the vendor's LAN ("local")
// HTTP API.
//
// The device listens on plain HTTP port 80 and takes a JSON envelope with a
// "Command" field at POST /post. It answers {"error_code":0} on success; a
// non-zero error_code means the command was rejected and the panel keeps
// showing the previous frame.
//
// The panel only renders one of its built-in channels, so text and animation
// must be written to the custom channel first (Channel/SelectIndex 0).
package pixoo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/csubj/displays/internal/device"
)

// customChannel is the Pixoo channel that shows locally pushed content. The
// vendor app calls it "Custom"; every local-API write targets it.
const customChannel = 0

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
	// piling up in the panel's text slots.
	textID atomic.Int32
	// picID identifies an uploaded animation.
	picID atomic.Int32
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

type response struct {
	ErrorCode   int `json:"error_code"`
	ReturnValue int `json:"ReturnValue"`
	// Some firmware answers with ErrorCode spelled differently; keep both.
	ErrCode int `json:"ErrorCode"`
}

// post sends one command envelope and checks the panel's error code.
func (c *Client) post(ctx context.Context, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("pixoo %s: encode: %w", c.name, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/post", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("pixoo %s: build request: %w", c.name, err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("pixoo %s: %w: %w", c.name, device.ErrDeviceOffline, err)
	}
	defer resp.Body.Close()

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
	if r.ErrorCode != 0 || r.ErrCode != 0 {
		code := r.ErrorCode
		if code == 0 {
			code = r.ErrCode
		}
		return fmt.Errorf("pixoo %s: device rejected command (error_code %d)", c.name, code)
	}
	return nil
}

// selectChannel switches the panel to the custom channel.
func (c *Client) selectChannel(ctx context.Context) error {
	return c.post(ctx, map[string]any{
		"Command":     "Channel/SelectIndex",
		"SelectIndex": customChannel,
	})
}

// resetBuffer clears the custom channel's buffer (and any uploaded GIF).
func (c *Client) resetBuffer(ctx context.Context) error {
	return c.post(ctx, map[string]any{"Command": "Draw/ResetHttpGifId"})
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

// SendText draws text on the custom channel.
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
		font = 2 // 16px bitmap font; readable at 64x64 from across a room
	}
	speed := t.Speed
	if speed <= 0 {
		speed = 60
	}
	// Movement is 0 for a static line and 1 for a scrolling one.
	movement := 0
	if t.Scroll {
		movement = 1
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
		TextString string `json:"TextString"`
		Font       int    `json:"Font"`
		Speed      int    `json:"Speed"`
		Color      string `json:"Color"`
		Align      int    `json:"Align"`
		TextWidth  int    `json:"TextWidth"`
		Movement   int    `json:"Movement"`
	}{
		Command:    "Draw/SendHttpText",
		TextID:     id,
		TextString: t.Text,
		Font:       font,
		Speed:      speed,
		Color:      color,
		Align:      alignCode(t.Align),
		TextWidth:  c.width,
		Movement:   movement,
	})
}

// Clear blanks the custom channel.
func (c *Client) Clear(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.selectChannel(ctx); err != nil {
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

// Probe reads the custom channel's GIF id, which is a no-op for the display.
func (c *Client) Probe(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.post(ctx, map[string]any{"Command": "Draw/GetHttpGifId"})
}

// SendFrames uploads an animation frame by frame. Each frame must be raw RGB24
// (Width*Height*3 bytes). The panel shows the animation as soon as the last
// frame arrives.
func (c *Client) SendFrames(ctx context.Context, frames []device.Frame, frameDelayMS int) error {
	if len(frames) == 0 {
		return c.Clear(ctx)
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
	// PicSpeed is a delay in milliseconds, capped by the firmware.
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

	picID := int(c.picID.Add(1))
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

func defaultColor(s string) string {
	if s == "" {
		return "#FFFFFF"
	}
	return s
}

// compile-time checks
var (
	_ device.Device = (*Client)(nil)
	_ device.Framer = (*Client)(nil)
)
