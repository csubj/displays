// Package awtrix drives an Ulanzi TC001/TC002 pixel clock running Awtrix 3
// custom firmware.
//
// Awtrix 3 exposes a plain HTTP API on port 80 with no authentication:
// POST /api/notify shows a message, /api/settings changes panel settings and
// /api/stats reports state. The stock Ulanzi firmware has no local API, so the
// panel must be reflashed once before this driver can reach it.
package awtrix

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/csubj/displays/internal/device"
)

type Client struct {
	name    string
	baseURL string
	width   int
	height  int
	hc      *http.Client
	mu      sync.Mutex
}

// New builds a client for one Awtrix panel.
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
				DisableKeepAlives: true,
			},
		},
	}, nil
}

func (c *Client) Name() string      { return c.name }
func (c *Client) Kind() device.Kind { return device.KindAwtrix }

// do performs one API call and drains the body so the tiny ESP32 web server is
// free again immediately.
func (c *Client) do(ctx context.Context, method, path string, payload any) ([]byte, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("awtrix %s: encode: %w", c.name, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("awtrix %s: build request: %w", c.name, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("awtrix %s: %w: %w", c.name, device.ErrDeviceOffline, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("awtrix %s: read response: %w", c.name, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("awtrix %s: HTTP %d: %s", c.name, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// notifyPayload mirrors the fields /api/notify accepts. Omitted fields fall
// back to the panel's own defaults.
type notifyPayload struct {
	Text        string `json:"text"`
	TextCase    int    `json:"textCase,omitempty"`
	Color       []int  `json:"color,omitempty"`
	Duration    int    `json:"duration,omitempty"`
	Repeat      int    `json:"repeat,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Stack       bool   `json:"stack,omitempty"`
	Wakeup      bool   `json:"wakeup,omitempty"`
	ScrollSpeed int    `json:"scrollSpeed,omitempty"`
}

// SendText shows a message. Awtrix scrolls anything wider than the panel
// automatically, so Scroll is informational here.
func (c *Client) SendText(ctx context.Context, t device.Text) error {
	text := t.Text
	if strings.TrimSpace(text) == "" {
		return c.Clear(ctx)
	}
	p := notifyPayload{
		Text: text,
		// 2 = show exactly as sent. Without it the panel applies its global
		// UPPERCASE setting (on by default) and the caller's casing is lost.
		TextCase: 2,
		Icon:     t.Icon,
		Duration: t.DurationSeconds,
		Repeat:   t.Repeat,
		Stack:    t.Stack,
		Wakeup:   t.Wakeup,
	}
	if t.Color != "" {
		r, g, b, err := device.ParseColor(t.Color)
		if err != nil {
			return err
		}
		p.Color = []int{r, g, b}
	}
	// Awtrix takes a percentage of its own scroll speed, so the neutral
	// "percent of default" value passes straight through.
	if t.Speed > 0 {
		p.ScrollSpeed = t.Speed
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodPost, "/api/notify", p)
	return err
}

// Clear removes the current message. Awtrix has no dedicated "blank the
// matrix" endpoint; a one-second empty notification dismisses the notification
// stack and falls back to the app loop, which then shows the next app.
func (c *Client) Clear(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodPost, "/api/notify", notifyPayload{Text: "", Duration: 1})
	return err
}

// SetBrightness maps 0-100 onto the Awtrix BRI setting (0-255).
func (c *Client) SetBrightness(ctx context.Context, percent int) error {
	if percent < 0 || percent > 100 {
		return fmt.Errorf("awtrix %s: brightness %d out of range 0-100", c.name, percent)
	}
	bri := percent * 255 / 100
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodPost, "/api/settings", map[string]int{"BRI": bri})
	return err
}

// Probe reads /api/stats.
func (c *Client) Probe(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodGet, "/api/stats", nil)
	return err
}

// compile-time check
var _ device.Device = (*Client)(nil)
