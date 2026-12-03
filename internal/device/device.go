// Package device defines the transport-neutral device model that the HTTP API
// and the (future) scheduler both talk to.
//
// The two supported panels are driven over plain HTTP on the LAN:
//
//   - Divoom Pixoo-64: the vendor's "local API" (POST http://<ip>/post with a
//     JSON envelope containing a Command string).
//   - Ulanzi TC002: Awtrix NG custom firmware (POST http://<ip>/api/v1/notifications).
//
// Both devices are single-client, single-frame and memory-constrained. Nothing
// here retries a write on its own; callers that care must retry, and every
// driver serialises calls per device so two events never interleave half-drawn
// frames.
package device

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Kind identifies a panel family and therefore a driver.
type Kind string

const (
	KindPixoo  Kind = "pixoo"  // Divoom Pixoo-64 / Pixoo-Max local API
	KindAwtrix Kind = "awtrix" // Ulanzi TC001/TC002 running Awtrix NG
)

// ErrUnsupported is returned by a driver that cannot honour a request (for
// example a frame upload on a panel that only renders text).
var ErrUnsupported = errors.New("device: operation not supported by this device")

// ErrDeviceOffline is returned when the panel does not answer within its
// timeout. The panel is on a DHCP reservation; a timeout usually means the
// reservation moved, the device is powered off, or it dropped off WiFi.
var ErrDeviceOffline = errors.New("device: panel did not respond")

// Align is horizontal text alignment inside the panel.
type Align string

const (
	AlignLeft   Align = "left"
	AlignCenter Align = "center"
	AlignRight  Align = "right"
)

// Text is a request to put text on a panel. Zero values mean "driver default",
// which keeps callers from having to know each panel's quirks.
type Text struct {
	Text string
	// Color is "#RRGGBB". Empty means a driver default (white).
	Color string
	// Font is a driver-specific font id. 0 means default.
	Font int
	// Speed is the scroll speed as a percentage of the panel's own default
	// (100 = default, 200 = twice as fast, 50 = half). 0 means default. The
	// Pixoo driver converts this to the firmware's millisecond step delay;
	// Awtrix takes the percentage directly.
	Speed int
	// Align places the text when Scroll is false.
	Align Align
	// Scroll makes the text move across the panel.
	Scroll bool
	// DurationSeconds is how long the message stays up. 0 means the panel's
	// own default (Awtrix NG: its app duration setting; Pixoo: until replaced).
	DurationSeconds int
	// Repeat is how many times the message repeats. 0 means once: Awtrix NG
	// then keeps it up for DurationSeconds instead of counting runs.
	Repeat int
	// Stack queues the message behind the current one instead of replacing it
	// (Awtrix only).
	Stack bool
	// Wakeup turns the panel on for this message (Awtrix only).
	Wakeup bool
	// Icon is a driver-specific icon name/id (Awtrix only).
	Icon string
}

// Frame is one animation frame: raw RGB24 pixels, Width*Height*3 bytes,
// row-major, no padding.
type Frame struct {
	Width  int
	Height int
	Pixels []byte
}

// Config is one entry of the service config file.
type Config struct {
	Name string `json:"name"`
	Kind Kind   `json:"kind"`
	// Address is the panel's LAN address, either "10.0.0.61" or
	// "10.0.0.61:80". A hostname works too; the device must have a DHCP
	// reservation so it never moves.
	Address string `json:"address"`
	// Width and Height describe the panel's matrix. Pixoo-64 is 64x64; a
	// TC001 running Awtrix NG is 32x8. A TC002 shows 52x16 natively and draws
	// 32x8 pushed apps at double size, so 32x8 keeps one config shape for both.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Timeout bounds a single HTTP call to the panel. Default 5s.
	TimeoutSeconds int `json:"timeout_seconds"`
}

// Device is one managed panel.
type Device interface {
	Name() string
	Kind() Kind
	// SendText draws (or scrolls) text on the panel.
	SendText(ctx context.Context, t Text) error
	// Clear removes whatever is currently on the panel. A panel that falls
	// back to its own app rotation afterwards (Awtrix NG) may show its clock
	// face instead of a blank matrix.
	Clear(ctx context.Context) error
	// SetBrightness sets panel brightness 0-100.
	SetBrightness(ctx context.Context, percent int) error
	// Probe checks reachability without changing what is displayed.
	Probe(ctx context.Context) error
}

// Framer is implemented by panels that can display uploaded pixel frames.
// It is deliberately separate from Device so animation support can land per
// driver without changing the text path.
type Framer interface {
	// Size is the panel's matrix, which is the only geometry an uploaded
	// frame may have.
	Size() (width, height int)
	// MaxFrames is the longest animation the firmware accepts. Uploads longer
	// than this have been reported to crash or wedge the panel.
	MaxFrames() int
	// SendFrames uploads an animation and starts playing it.
	SendFrames(ctx context.Context, frames []Frame, frameDelayMS int) error
}

// GIF is a request to play an animation by reference rather than by uploading
// its pixels: the panel fetches and loops the file itself.
type GIF struct {
	// URL is an absolute http(s) address the panel can reach. The panel
	// downloads on its own, so the host has to be on the panel's LAN or
	// reachable from it — a cluster-internal Service name will not do.
	URL string
}

// GIFPlayer is implemented by panels that can hand a URL to their own
// renderer. It is separate from Framer because the two paths have different
// failure modes: a frame upload is confirmed frame by frame, while a GIF URL
// is acknowledged before the panel has fetched anything.
type GIFPlayer interface {
	PlayGIF(ctx context.Context, g GIF) error
}

// Normalize fills defaults and validates a config entry.
func (c Config) Normalize() (Config, error) {
	if c.Name == "" {
		return c, errors.New("device config: name is required")
	}
	switch c.Kind {
	case KindPixoo, KindAwtrix:
	default:
		return c, fmt.Errorf("device config %q: unknown kind %q", c.Name, c.Kind)
	}
	if c.Address == "" {
		return c, fmt.Errorf("device config %q: address is required", c.Name)
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = 5
	}
	if c.Width <= 0 || c.Height <= 0 {
		switch c.Kind {
		case KindPixoo:
			c.Width, c.Height = 64, 64
		case KindAwtrix:
			c.Width, c.Height = 32, 8
		}
	}
	return c, nil
}

// Timeout returns the per-request timeout.
func (c Config) Timeout() time.Duration {
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// ParseColor turns "#RRGGBB" or "RRGGBB" into 0-255 components.
func ParseColor(s string) (r, g, b int, err error) {
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	if len(s) != 6 {
		return 0, 0, 0, fmt.Errorf("device: color %q is not #RRGGBB", s)
	}
	var v uint32
	if _, err := fmt.Sscanf(s, "%06x", &v); err != nil {
		return 0, 0, 0, fmt.Errorf("device: color %q is not #RRGGBB", s)
	}
	return int(v >> 16 & 0xff), int(v >> 8 & 0xff), int(v & 0xff), nil
}
