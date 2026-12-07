// Package bussession runs timed bus board sessions on a panel.
//
// A session polls OneBusAway for its preset's stops, asks the busboard
// planner once a second whether the panel needs a repaint, composes the
// board over the weather-matched background and uploads it through the panel
// arbiter. It ends by itself at its end time and hands the panel back.
package bussession

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/csubj/displays/internal/busboard"
	"github.com/csubj/displays/internal/config"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/transit"
	"github.com/csubj/displays/internal/weather"
)

// Duration limits for a session.
const (
	DefaultDuration = 15 * time.Minute
	MaxDuration     = 120 * time.Minute
)

// ErrUnknownBoard is returned by Start for a preset this panel does not have.
var ErrUnknownBoard = errors.New("bussession: unknown bus board")

// Arrivals is the slice of transit.Client a session needs.
type Arrivals interface {
	Arrivals(ctx context.Context, stopID string, lookahead, ttl time.Duration) (transit.Arrivals, error)
}

// Manager runs at most one session on one panel.
type Manager struct {
	Device      string
	Framer      device.Framer
	Arbiter     *panel.Arbiter
	Transit     Arrivals
	Backgrounds *busboard.Backgrounds
	// Boards are the presets bound to this device, by name.
	Boards map[string]config.BusBoard
	// Weather returns the latest weather reading, or nil (no idle loop, or
	// no answer yet).
	Weather func() *weather.Current
	Log     *slog.Logger
	// Now and Tick are injectable for tests. Tick defaults to 1s.
	Now  func() time.Time
	Tick time.Duration
	// Wait sleeps for d or until ctx ends; tests replace it to drive a fake
	// clock. Default: a real timer.
	Wait func(ctx context.Context, d time.Duration) bool
	// Delivery, when set, puts each board on the panel: hosted by URL when
	// configured, frame push otherwise or as the fallback. Nil pushes
	// through Framer directly.
	Delivery *hosted.Deliverer

	mu  sync.Mutex
	cur *run
}

// Status is a session's state for the API.
type Status struct {
	Device string     `json:"device"`
	Active bool       `json:"active"`
	Board  string     `json:"board,omitempty"`
	Until  *time.Time `json:"until,omitempty"`
	// LastPaint is when the last board finished uploading.
	LastPaint *time.Time `json:"last_paint,omitempty"`
	// DataAgeSeconds is the age of the oldest stop's last good poll.
	DataAgeSeconds *float64   `json:"data_age_seconds,omitempty"`
	ClockOffsetMS  int64      `json:"clock_offset_ms"`
	SuspendedUntil *time.Time `json:"suspended_until,omitempty"`
	LastError      string     `json:"last_error,omitempty"`
	Overlay        string     `json:"overlay"`
	Boards         []string   `json:"boards"`
	// Delivery is how the last board reached the panel ("hosted" or
	// "push"); FallbackReason and HostedBackoffUntil as in idle.Status.
	Delivery           string     `json:"delivery,omitempty"`
	FallbackReason     string     `json:"fallback_reason,omitempty"`
	HostedBackoffUntil *time.Time `json:"hosted_backoff_until,omitempty"`
}

type run struct {
	board  config.BusBoard
	until  time.Time
	cancel context.CancelFunc
	done   chan struct{}
	token  int

	mu        sync.Mutex
	feeds     []busboard.Feed
	polled    []bool
	lastError string
	lastPaint time.Time
	clock     busboard.ClockOffset
	upload    *busboard.UploadEstimate
	delivery  *hosted.Result
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) log() *slog.Logger {
	if m.Log != nil {
		return m.Log
	}
	return slog.Default()
}

func (m *Manager) wait(ctx context.Context, d time.Duration) bool {
	if m.Wait != nil {
		return m.Wait(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// BoardNames lists the presets bound to this device.
func (m *Manager) BoardNames() []string {
	out := make([]string, 0, len(m.Boards))
	for n := range m.Boards {
		out = append(out, n)
	}
	return out
}

// Start begins (or replaces) a session. d <= 0 means DefaultDuration; longer
// than MaxDuration is capped. It returns the effective end time.
func (m *Manager) Start(board string, d time.Duration) (time.Time, error) {
	b, ok := m.Boards[board]
	if !ok {
		return time.Time{}, fmt.Errorf("%w %q for device %q (boards: %v)", ErrUnknownBoard, board, m.Device, m.BoardNames())
	}
	if d <= 0 {
		d = DefaultDuration
	}
	d = min(d, MaxDuration)
	until := m.now().Add(d)

	ctx, cancel := context.WithCancel(context.Background())
	r := &run{board: b, until: until, cancel: cancel, done: make(chan struct{}),
		feeds:  make([]busboard.Feed, len(b.Stops)),
		polled: make([]bool, len(b.Stops)),
		upload: busboard.NewUploadEstimate(m.Backgrounds.FrameCount())}
	for i, s := range b.Stops {
		r.feeds[i].Stop = busboard.Stop{ID: s.ID, Label: s.Label, Routes: s.Routes}
	}

	m.mu.Lock()
	prev := m.cur
	m.cur = r
	m.mu.Unlock()
	if prev != nil {
		prev.cancel()
	}
	r.token = m.Arbiter.StartSession(board, until, cancel)
	go m.loop(ctx, r)
	m.log().Info("bus: session started", "device", m.Device, "board", board, "until", until)
	return until, nil
}

// Stop ends the active session and hands the panel back. It reports whether
// a session was running.
func (m *Manager) Stop() bool {
	m.mu.Lock()
	r := m.cur
	m.cur = nil
	m.mu.Unlock()
	if r == nil {
		return false
	}
	r.cancel()
	m.Arbiter.EndSessionIf(r.token, true)
	return true
}

// Wait blocks until the active session's goroutine exits (tests).
func (m *Manager) WaitDone() {
	m.mu.Lock()
	r := m.cur
	m.mu.Unlock()
	if r != nil {
		<-r.done
	}
}

// Status reports the active session.
func (m *Manager) Status() Status {
	st := Status{Device: m.Device, Overlay: "composite", Boards: m.BoardNames()}
	m.mu.Lock()
	r := m.cur
	m.mu.Unlock()
	if r == nil {
		return st
	}
	select {
	case <-r.done:
		return st
	default:
	}
	st.Active, st.Board = true, r.board.Name
	until := r.until
	st.Until = &until
	if ps := m.Arbiter.Status(); ps.TransientUntil != nil {
		st.SuspendedUntil = ps.TransientUntil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.lastPaint.IsZero() {
		lp := r.lastPaint
		st.LastPaint = &lp
	}
	st.LastError = r.lastError
	if d := r.delivery; d != nil {
		st.Delivery, st.FallbackReason = string(d.Via), d.Reason
		if m.now().Before(d.BackoffUntil) {
			until := d.BackoffUntil
			st.HostedBackoffUntil = &until
		}
	}
	st.ClockOffsetMS = r.clock.Get().Milliseconds()
	now := m.now().Add(r.clock.Get())
	var oldest time.Time
	for _, f := range r.feeds {
		if f.LastSuccess.IsZero() {
			oldest = time.Time{}
			break
		}
		if oldest.IsZero() || f.LastSuccess.Before(oldest) {
			oldest = f.LastSuccess
		}
	}
	if !oldest.IsZero() {
		age := now.Sub(oldest).Seconds()
		st.DataAgeSeconds = &age
	}
	return st
}

func (m *Manager) loop(ctx context.Context, r *run) {
	defer close(r.done)
	defer func() {
		m.mu.Lock()
		if m.cur == r {
			m.cur = nil
		}
		m.mu.Unlock()
	}()
	go m.poll(ctx, r)

	tick := m.Tick
	if tick <= 0 {
		tick = time.Second
	}
	planner := busboard.Planner{}
	var shown *busboard.Shown
	var shownBG string
	for {
		if ctx.Err() != nil {
			return
		}
		if !m.now().Before(r.until) {
			m.log().Info("bus: session expired", "device", m.Device, "board", r.board.Name)
			m.Arbiter.EndSessionIf(r.token, true)
			r.cancel()
			return
		}
		if m.Arbiter.Owner() != panel.OwnerSession {
			// A transient write has the panel; repaint from scratch when it
			// lets go.
			shown = nil
		} else if feeds, ready := r.snapshot(); ready {
			shown, shownBG = m.step(ctx, r, planner, feeds, shown, shownBG)
		}
		if !m.wait(ctx, tick) {
			return
		}
	}
}

// step runs one planner decision and, if needed, one paint.
func (m *Manager) step(ctx context.Context, r *run, planner busboard.Planner, feeds []busboard.Feed,
	shown *busboard.Shown, shownBG string) (*busboard.Shown, string) {
	offset := r.clock.Get()
	now := m.now().Add(offset)
	u := r.upload.Get()
	dec := planner.Decide(now, u, r.board.Stops[0].Label, feeds, shown)
	if len(r.board.Stops) > 1 {
		dec.Board.Title = r.board.Name
	}
	var reading *weather.Current
	if m.Weather != nil {
		reading = m.Weather()
	}
	livery := busboard.LiveryFor(dec.Board)
	cond, tod := m.Backgrounds.Pick(reading, now)
	bgKey := string(livery) + "/" + cond + "-" + string(tod)
	if !dec.Paint && shown != nil && bgKey != shownBG && !now.Before(shown.CapFrom.Add(busboard.DefaultCap)) {
		// The weather, day/night or livery changed: a regular repaint.
		dec.Paint, dec.Regular = true, true
	}
	if !dec.Paint {
		return shown, shownBG
	}
	bg, delay, err := m.Backgrounds.Frames(livery, cond, tod)
	if err != nil {
		r.setError(err)
		return shown, shownBG
	}
	frames, err := busboard.Compose(bg, dec.Board)
	if err != nil {
		r.setError(err)
		return shown, shownBG
	}
	start := time.Now()
	res := hosted.Result{Via: hosted.ViaPush}
	err = m.Arbiter.Paint(ctx, panel.OwnerSession, func(ctx context.Context) error {
		if m.Delivery != nil {
			var err error
			res, err = m.Delivery.Deliver(ctx, hosted.Paint{Frames: frames, Delay: delay})
			return err
		}
		return m.Framer.SendFrames(ctx, frames, delay)
	})
	if errors.Is(err, panel.ErrNotOwner) || ctx.Err() != nil {
		return nil, ""
	}
	if err != nil {
		r.setError(fmt.Errorf("upload: %w", err))
		m.log().Warn("bus: upload failed", "device", m.Device, "error", err)
		return shown, shownBG
	}
	switch {
	case m.Delivery != nil:
		// Play command to confirmed fetch (hosted), or to the end of the
		// push, on the deliverer's clock.
		r.upload.Observe(res.Took)
	case m.Now == nil:
		r.upload.Observe(time.Since(start))
	}
	r.mu.Lock()
	r.delivery = &res
	r.mu.Unlock()
	land := m.now().Add(offset)
	capFrom := now
	if !dec.Regular && shown != nil {
		capFrom = shown.CapFrom
	}
	r.mu.Lock()
	r.lastPaint = land
	r.mu.Unlock()
	return &busboard.Shown{Board: dec.Board, Start: now, Land: land, CapFrom: capFrom}, bgKey
}

func (r *run) setError(err error) {
	r.mu.Lock()
	r.lastError = err.Error()
	r.mu.Unlock()
}

// snapshot copies the feeds; ready is false until every stop has been polled
// at least once (successfully or not), so the first paint is not a misleading
// "no buses".
func (r *run) snapshot() ([]busboard.Feed, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.polled {
		if !p {
			return nil, false
		}
	}
	return append([]busboard.Feed(nil), r.feeds...), true
}

func (m *Manager) poll(ctx context.Context, r *run) {
	every := time.Duration(r.board.PollSeconds) * time.Second
	lookahead := time.Duration(r.board.LookaheadMinutes) * time.Minute
	for {
		var errs []string
		for i, s := range r.board.Stops {
			a, err := m.Transit.Arrivals(ctx, s.ID, lookahead, every)
			if ctx.Err() != nil {
				return
			}
			r.mu.Lock()
			r.polled[i] = true
			if err != nil {
				errs = append(errs, err.Error())
				m.log().Warn("bus: arrivals failed", "device", m.Device, "stop", s.ID, "error", err)
			} else {
				r.clock.Observe(a.ServerTime, a.FetchedAt)
				r.feeds[i].Arrivals = a.List
				r.feeds[i].LastSuccess = a.FetchedAt.Add(r.clock.Get())
			}
			r.mu.Unlock()
		}
		r.mu.Lock()
		if len(errs) > 0 {
			r.lastError = errs[0]
		} else {
			r.lastError = ""
		}
		r.mu.Unlock()
		if !m.wait(ctx, every) {
			return
		}
	}
}
