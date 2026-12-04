package busboard

import (
	"sync"
	"time"
)

// DefaultCap is the minimum gap between two repaints that are not exempt.
const DefaultCap = 60 * time.Second

// Shown is the board currently on the panel.
type Shown struct {
	Board Board
	// Start is when its upload began; Land when it finished.
	Start, Land time.Time
	// CapFrom is the start of the last regular (non-exempt) paint. The cap
	// runs from it, so an exempt paint between two regular ones does not
	// shift the regular paints out of step with the soonest countdown.
	CapFrom time.Time
}

// Planner decides, once per tick, whether to repaint. It holds no state of
// its own: the caller passes what is on screen.
type Planner struct {
	// Cap is the minimum gap between regular paint starts. Default
	// DefaultCap.
	Cap time.Duration
	// Rows on the board. Default DefaultRows.
	Rows int
}

func (p Planner) cap() time.Duration {
	if p.Cap > 0 {
		return p.Cap
	}
	return DefaultCap
}

// Slack covers a one-second tick and a quarter of the upload-time estimate,
// so "the next paint lands by" bounds hold when an upload runs slow.
func Slack(upload time.Duration) time.Duration { return 2*time.Second + upload/4 }

// Decision is the planner's answer for one tick.
type Decision struct {
	Board Board
	Paint bool
	// Regular is true for a paint that restarts the cap (every paint except
	// an exempt one made while the cap is still running).
	Regular bool
}

// Decide builds the board a paint started now would show (landing after
// upload) and reports whether to paint it.
//
// A paint happens when:
//   - nothing is on screen yet (the session's first paint);
//   - an exempt event occurred: a shown arrival has passed, a shown arrival
//     became due, the board switched to or from "no buses", or fresh data
//     moved the soonest arrival earlier so the panel now shows more minutes
//     than remain. These ignore the cap;
//   - the cap has elapsed, the board looks different, and the soonest
//     arrival on screen is no longer exact. Waiting for that last condition
//     keeps paints in step with the soonest countdown, so it is exact right
//     after each paint, and folds other changes into the same upload.
func (p Planner) Decide(now time.Time, upload time.Duration, title string, feeds []Feed, shown *Shown) Decision {
	land := now.Add(upload)
	slack := Slack(upload)
	regular := func() Decision {
		return Decision{Board: Build(title, feeds, land, now.Add(p.cap()).Add(upload), slack, p.Rows), Paint: true, Regular: true}
	}
	if shown == nil {
		return regular()
	}
	capEnd := shown.CapFrom.Add(p.cap())
	if now.Before(capEnd) {
		// Only an exempt paint is allowed; the next regular paint can land
		// no earlier than the cap end plus the upload.
		b := Build(title, feeds, land, capEnd.Add(upload), slack, p.Rows)
		return Decision{Board: b, Paint: exempt(shown.Board, b, land)}
	}
	d := regular()
	if exempt(shown.Board, d.Board, land) {
		return d
	}
	if d.Board.Key() == shown.Board.Key() || !leadStale(shown.Board, d.Board) {
		d.Paint, d.Regular = false, false
	}
	return d
}

// exempt reports a change that must reach the panel without waiting for the
// cap.
func exempt(shown, next Board, land time.Time) bool {
	if shown.Empty() != next.Empty() {
		return true
	}
	nextTrips := map[string]Time{}
	for _, t := range next.times() {
		nextTrips[t.Trip] = t
	}
	for _, t := range shown.times() {
		if t.At.Before(land) {
			return true // departed
		}
		if n, ok := nextTrips[t.Trip]; ok && n.Due && !t.Due {
			return true // became due
		}
		if l := next.Lead; l != nil && t.Trip == l.Trip && value(t) > value(*l) {
			return true // the soonest arrival on screen is overstated
		}
	}
	return false
}

// value is a countdown as a number, due counting as zero.
func value(t Time) int {
	if t.Due {
		return 0
	}
	return t.Minutes
}

// leadStale reports whether the soonest arrival, as the panel shows it, no
// longer matches its exact value.
func leadStale(shown, next Board) bool {
	if next.Lead == nil {
		return true
	}
	for _, t := range shown.times() {
		if t.Trip == next.Lead.Trip {
			return t.Minutes != next.Lead.Minutes || t.Due != next.Lead.Due || t.Confirmed != next.Lead.Confirmed
		}
	}
	// A different arrival is now the soonest.
	return true
}

// UploadEstimate tracks how long a paint takes to reach the panel, as an
// exponentially weighted moving average of measured uploads.
type UploadEstimate struct {
	mu sync.Mutex
	d  time.Duration
}

// PixooCommandGap is the driver's pacing between panel commands.
const PixooCommandGap = 200 * time.Millisecond

// NewUploadEstimate seeds the estimate for an upload of frames frames: three
// setup commands plus one command per frame.
func NewUploadEstimate(frames int) *UploadEstimate {
	return &UploadEstimate{d: time.Duration(3+frames) * PixooCommandGap}
}

// Get returns the current estimate.
func (u *UploadEstimate) Get() time.Duration {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.d
}

// Observe folds in one measured upload.
func (u *UploadEstimate) Observe(d time.Duration) {
	if d <= 0 {
		return
	}
	u.mu.Lock()
	u.d = (u.d + d) / 2
	u.mu.Unlock()
}

// MaxClockOffset bounds a believable difference between the OneBusAway
// server clock and the local clock.
const MaxClockOffset = 2 * time.Minute

// ClockOffset tracks the OneBusAway server clock against the local clock, so
// countdowns follow the clock the predictions were made with.
type ClockOffset struct {
	mu  sync.Mutex
	d   time.Duration
	set bool
}

// Observe folds in one response: server is its currentTime, local the local
// time it arrived. Samples beyond MaxClockOffset are ignored as bad data and
// reported false.
func (c *ClockOffset) Observe(server, local time.Time) bool {
	if server.IsZero() || local.IsZero() {
		return false
	}
	s := server.Sub(local)
	if s > MaxClockOffset || s < -MaxClockOffset {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.set {
		c.d, c.set = s, true
	} else {
		c.d = c.d + (s-c.d)*3/10
	}
	return true
}

// Get returns the smoothed offset (server minus local).
func (c *ClockOffset) Get() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.d
}
