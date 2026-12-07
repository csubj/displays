package hosted

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/csubj/displays/internal/device"
)

// Defaults for a Deliverer.
const (
	DefaultConfirmTimeout = 10 * time.Second
	DefaultBackoff        = 10 * time.Minute
	// MaxURLBytes is the longest URL the Pixoo fetches reliably (Divoom's
	// MCP limits device URLs to under 256 bytes).
	MaxURLBytes = 255
)

// Via says how a paint reached the panel.
type Via string

const (
	ViaHosted Via = "hosted"
	ViaPush   Via = "push"
)

// Fallback reasons, as reported in status.
const (
	ReasonFetchTimeout  = "fetch timeout"
	ReasonTooManyColors = "too many colours"
	ReasonURLTooLong    = "url too long"
)

// Paint is one animation to put on the panel.
type Paint struct {
	Frames []device.Frame
	// Delay is the per-frame delay in milliseconds.
	Delay int
}

// Result describes one delivery.
type Result struct {
	Via Via
	// Reason is why a paint was pushed although hosting is configured: the
	// failure of this paint, or the one that started the active back-off.
	// Empty for hosted paints and for push-only setups.
	Reason string
	// BackoffUntil is when hosted playback is tried again; zero when not
	// backed off.
	BackoffUntil time.Time
	// Took is from the start of Deliver to the confirmed fetch (hosted) or
	// the end of the push.
	Took time.Duration
}

// Deliverer puts animations on one panel: hosted first when configured, frame
// push otherwise or as the fallback. It is not a lock: callers run Deliver
// under the panel's arbiter, so the confirmation wait and any fallback push
// happen while the paint still owns the panel.
type Deliverer struct {
	Device string
	Framer device.Framer
	// Player plays a URL on the panel; nil means push only.
	Player device.GIFPlayer
	Store  *Store
	// BaseURL is config.File.PublicBaseURL; empty means push only.
	BaseURL        string
	ConfirmTimeout time.Duration
	Backoff        time.Duration
	Now            func() time.Time

	mu           sync.Mutex
	plays        uint64
	backoffUntil time.Time
	backoffWhy   string
}

func (d *Deliverer) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Hosting reports whether hosted playback is configured at all.
func (d *Deliverer) Hosting() bool {
	return d != nil && d.BaseURL != "" && d.Player != nil && d.Store != nil
}

// Deliver shows p on the panel. A hosted play counts only once the panel has
// fetched its one-time URL within ConfirmTimeout; otherwise, or when the play
// command fails, the same frames are pushed and hosted playback backs off.
// A cancelled ctx abandons the paint without a fallback.
func (d *Deliverer) Deliver(ctx context.Context, p Paint) (Result, error) {
	start := d.now()
	if !d.Hosting() {
		return d.push(ctx, start, p, "", time.Time{})
	}

	d.mu.Lock()
	until, why := d.backoffUntil, d.backoffWhy
	d.mu.Unlock()
	if start.Before(until) {
		return d.push(ctx, start, p, why, until)
	}

	raw, err := Encode(p.Frames, p.Delay)
	if errors.Is(err, ErrTooManyColors) {
		// A property of this paint, not of the path: no back-off.
		return d.push(ctx, start, p, ReasonTooManyColors, time.Time{})
	}
	if err != nil {
		return d.push(ctx, start, p, "encode: "+err.Error(), time.Time{})
	}

	key := d.Store.Put(d.Device, raw)
	d.mu.Lock()
	d.plays++
	n := strconv.FormatUint(d.plays, 10)
	d.mu.Unlock()
	u := fmt.Sprintf("%s/hosted/%s/%s.gif?n=%s", d.BaseURL, url.PathEscape(d.Device), key, n)
	if len(u) > MaxURLBytes {
		return d.fail(ctx, start, p, ReasonURLTooLong)
	}

	fetched, cancel := d.Store.Expect(d.Device, key, n)
	defer cancel()
	if err := d.Player.PlayGIF(ctx, device.GIF{URL: u}); err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return d.fail(ctx, start, p, "play: "+err.Error())
	}

	timeout := d.ConfirmTimeout
	if timeout <= 0 {
		timeout = DefaultConfirmTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-fetched:
		d.mu.Lock()
		d.backoffUntil, d.backoffWhy = time.Time{}, ""
		d.mu.Unlock()
		return Result{Via: ViaHosted, Took: d.now().Sub(start)}, nil
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case <-timer.C:
		return d.fail(ctx, start, p, ReasonFetchTimeout)
	}
}

// fail starts the back-off and pushes the paint instead.
func (d *Deliverer) fail(ctx context.Context, start time.Time, p Paint, why string) (Result, error) {
	backoff := d.Backoff
	if backoff <= 0 {
		backoff = DefaultBackoff
	}
	until := d.now().Add(backoff)
	d.mu.Lock()
	d.backoffUntil, d.backoffWhy = until, why
	d.mu.Unlock()
	return d.push(ctx, start, p, why, until)
}

func (d *Deliverer) push(ctx context.Context, start time.Time, p Paint, why string, until time.Time) (Result, error) {
	frames := p.Frames
	if max := d.Framer.MaxFrames(); max > 0 && len(frames) > max {
		frames = frames[:max]
	}
	err := d.Framer.SendFrames(ctx, frames, p.Delay)
	return Result{Via: ViaPush, Reason: why, BackoffUntil: until, Took: d.now().Sub(start)}, err
}
