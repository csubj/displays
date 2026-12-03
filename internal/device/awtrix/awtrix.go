// Package awtrix drives an Ulanzi TC001/TC002 pixel clock running Awtrix NG
// firmware (https://github.com/Blueforcer/awtrix-ng), the successor to Awtrix 3.
//
// Awtrix NG exposes a plain HTTP API on port 80 with no authentication by
// default: POST /api/v1/notifications shows a message, DELETE
// /api/v1/notifications/active dismisses it, PATCH /api/v1/settings changes
// panel settings and GET /api/v1/device reports state. The stock Ulanzi
// firmware has no local API, so the panel must be flashed once before this
// driver can reach it.
//
// The API validates strictly: an unknown key or an unknown enum value rejects
// the whole request with 422, and a body without Content-Type:
// application/json fails with 415. Every request below sends only keys that
// exist in the Awtrix NG schema.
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
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("awtrix %s: read response: %w", c.name, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("awtrix %s: HTTP %d: %s", c.name, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// scroll overrides the panel's text motion. Omitted fields keep the device
// default, so only the speed is sent.
type scroll struct {
	Speed int `json:"speed,omitempty"`
}

// notifyPayload mirrors the fields POST /api/v1/notifications accepts. Omitted
// fields fall back to the panel's own defaults. Time fields are milliseconds.
type notifyPayload struct {
	Text       string `json:"text"`
	TextCase   string `json:"textCase,omitempty"`
	TextColor  []int  `json:"textColor,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
	Repeat     int    `json:"repeat,omitempty"`
	Icon       string `json:"icon,omitempty"`
	// Stack is always sent: the Awtrix NG default is true (queue behind the
	// current notification), while the service model treats a false Stack as
	// "replace what is showing".
	Stack  bool    `json:"stack"`
	Wakeup bool    `json:"wakeup,omitempty"`
	Scroll *scroll `json:"scroll,omitempty"`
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
		// asTyped shows the text exactly as sent. Without it the panel applies
		// its global uppercase setting (on by default) and the caller's casing
		// is lost.
		TextCase: "asTyped",
		Icon:     t.Icon,
		Stack:    t.Stack,
		Wakeup:   t.Wakeup,
	}
	if t.DurationSeconds > 0 {
		p.DurationMs = t.DurationSeconds * 1000
	}
	if t.Repeat > 0 {
		p.Repeat = t.Repeat
	}
	if t.Color != "" {
		r, g, b, err := device.ParseColor(t.Color)
		if err != nil {
			return err
		}
		p.TextColor = []int{r, g, b}
	}
	// Awtrix takes a percentage of its own scroll speed, so the neutral
	// "percent of default" value passes straight through.
	if t.Speed > 0 {
		p.Scroll = &scroll{Speed: t.Speed}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodPost, "/api/v1/notifications", p)
	return err
}

// Clear dismisses the notification on screen, which falls back to the app loop
// and shows the next app in the rotation.
func (c *Client) Clear(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodDelete, "/api/v1/notifications/active", nil)
	return err
}

// SetBrightness maps 0-100 onto the Awtrix NG brightness setting (0-255).
func (c *Client) SetBrightness(ctx context.Context, percent int) error {
	if percent < 0 || percent > 100 {
		return fmt.Errorf("awtrix %s: brightness %d out of range 0-100", c.name, percent)
	}
	bri := percent * 255 / 100
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodPatch, "/api/v1/settings", map[string]int{"brightness": bri})
	return err
}

// Probe reads the device state.
func (c *Client) Probe(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.do(ctx, http.MethodGet, "/api/v1/device", nil)
	return err
}

// compile-time check
var _ device.Device = (*Client)(nil)
