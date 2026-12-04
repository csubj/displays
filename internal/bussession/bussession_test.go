package bussession

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/busboard"
	"github.com/csubj/displays/internal/config"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/transit"
)

// fakeClock advances only when the test says so; Wait blocks until the
// clock passes the deadline.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}
func (c *fakeClock) Wait(ctx context.Context, d time.Duration) bool {
	deadline := c.Now().Add(d)
	for c.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Microsecond):
		}
	}
	return ctx.Err() == nil
}

type fakeTransit struct {
	clk   *fakeClock
	calls atomic.Int32
	mu    sync.Mutex
	fail  error
	at    []time.Time
}

func (f *fakeTransit) Arrivals(_ context.Context, stop string, _, _ time.Duration) (transit.Arrivals, error) {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return transit.Arrivals{}, f.fail
	}
	now := f.clk.Now()
	out := transit.Arrivals{StopID: stop, ServerTime: now, FetchedAt: now}
	for i, at := range f.at {
		out.List = append(out.List, transit.Arrival{TripID: string(rune('a' + i)), ServiceDate: 1, Route: "21",
			Predicted: true, PredictedTime: at, ScheduledTime: at, LastUpdate: now})
	}
	return out, nil
}

type fakeFramer struct {
	mu      sync.Mutex
	uploads int
}

func (f *fakeFramer) Size() (int, int) { return 64, 64 }
func (f *fakeFramer) MaxFrames() int   { return 40 }
func (f *fakeFramer) SendFrames(_ context.Context, fr []device.Frame, _ int) error {
	if len(fr) != 20 {
		return errors.New("want 20 frames")
	}
	f.mu.Lock()
	f.uploads++
	f.mu.Unlock()
	return nil
}
func (f *fakeFramer) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.uploads }

type fakeIdle struct{ repaints atomic.Int32 }

func (f *fakeIdle) Repaint(context.Context) error { f.repaints.Add(1); return nil }

func setup(t *testing.T) (*Manager, *fakeClock, *fakeTransit, *fakeFramer, *fakeIdle) {
	t.Helper()
	clk := &fakeClock{t: time.Date(2026, 12, 3, 19, 0, 7, 0, time.Local)}
	bg, err := busboard.LoadBackgrounds(assets.Animations, map[busboard.Livery]string{busboard.Metro: assets.BusBoard})
	if err != nil {
		t.Fatal(err)
	}
	tr := &fakeTransit{clk: clk}
	for i := range 6 {
		tr.at = append(tr.at, clk.Now().Add(time.Duration(4*60+20+i*7*60)*time.Second))
	}
	fr := &fakeFramer{}
	fi := &fakeIdle{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	arb := &panel.Arbiter{Device: "pixoo-64", Idle: fi, Now: clk.Now, Log: log}
	m := &Manager{Device: "pixoo-64", Framer: fr, Arbiter: arb, Transit: tr, Backgrounds: bg,
		Boards: map[string]config.BusBoard{"home": {Name: "home", Device: "pixoo-64", PollSeconds: 30,
			LookaheadMinutes: 60, Stops: []config.BusStop{{ID: "1_22630", Label: "35th Elmgrove", Routes: []string{"21"}}}}},
		Log: log, Now: clk.Now, Wait: clk.Wait}
	return m, clk, tr, fr, fi
}

// advance moves the clock in 1 s steps, letting goroutines catch up.
func advance(clk *fakeClock, d time.Duration) {
	for s := time.Duration(0); s < d; s += time.Second {
		clk.Add(time.Second)
		time.Sleep(time.Millisecond)
	}
}

func TestFifteenMinuteSession(t *testing.T) {
	m, clk, tr, fr, fi := setup(t)
	until, err := m.Start("home", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !until.Equal(clk.Now().Add(DefaultDuration)) {
		t.Fatalf("until %v", until)
	}
	advance(clk, 3*time.Second)
	if fr.count() != 1 {
		t.Fatalf("first paint: %d uploads", fr.count())
	}
	st := m.Status()
	if !st.Active || st.Board != "home" || st.LastPaint == nil || st.DataAgeSeconds == nil || st.Overlay != "composite" {
		t.Fatalf("status %+v", st)
	}
	advance(clk, DefaultDuration)
	time.Sleep(20 * time.Millisecond)
	m.WaitDone()
	n := fr.count()
	// About one regular paint a minute plus a few exempt ones.
	if n < 12 || n > 24 {
		t.Fatalf("%d uploads in a 15-minute session", n)
	}
	if m.Status().Active || m.Arbiter.Status().Session != nil {
		t.Fatal("session still active after expiry")
	}
	time.Sleep(20 * time.Millisecond)
	if fi.repaints.Load() != 1 {
		t.Fatalf("hand back: %d idle repaints", fi.repaints.Load())
	}
	calls := tr.calls.Load()
	if calls < 25 || calls > 35 {
		t.Fatalf("%d upstream calls for a 30 s poll over 15 min", calls)
	}
	advance(clk, 2*time.Minute)
	if tr.calls.Load() != calls {
		t.Fatal("requests issued after the session ended")
	}
}

func TestUnknownBoardAndCap(t *testing.T) {
	m, clk, _, _, _ := setup(t)
	if _, err := m.Start("work", 0); !errors.Is(err, ErrUnknownBoard) || !strings.Contains(err.Error(), `"work"`) {
		t.Fatalf("unknown board: %v", err)
	}
	until, err := m.Start("home", 500*time.Minute)
	if err != nil || !until.Equal(clk.Now().Add(MaxDuration)) {
		t.Fatalf("cap: %v %v", until, err)
	}
	if !m.Stop() {
		t.Fatal("stop")
	}
}

func TestUpstreamFailureKeepsBoard(t *testing.T) {
	m, clk, tr, fr, _ := setup(t)
	if _, err := m.Start("home", 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	advance(clk, 5*time.Second)
	if fr.count() != 1 {
		t.Fatalf("first paint %d", fr.count())
	}
	tr.mu.Lock()
	tr.fail = &transit.CooldownError{Until: clk.Now().Add(time.Minute)}
	tr.mu.Unlock()
	advance(clk, 3*time.Minute)
	st := m.Status()
	if !strings.Contains(st.LastError, "rate limited") {
		t.Fatalf("last_error %q", st.LastError)
	}
	if fr.count() < 3 {
		t.Fatalf("the board must keep counting down during an outage: %d uploads", fr.count())
	}
	if *st.DataAgeSeconds < 150 {
		t.Fatalf("data age %v", *st.DataAgeSeconds)
	}
	tr.mu.Lock()
	tr.fail = nil
	tr.mu.Unlock()
	advance(clk, 40*time.Second)
	if st := m.Status(); st.LastError != "" || *st.DataAgeSeconds > 35 {
		t.Fatalf("after recovery %+v", st)
	}
	m.Stop()
}

func TestTransientSuspendsAndResumes(t *testing.T) {
	m, clk, _, fr, _ := setup(t)
	if _, err := m.Start("home", 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	advance(clk, 3*time.Second)
	_ = m.Arbiter.Transient(context.Background(), 20*time.Second, func(context.Context) error { return nil })
	before := fr.count()
	advance(clk, 15*time.Second)
	if fr.count() != before {
		t.Fatal("painted during the suspension")
	}
	if st := m.Status(); st.SuspendedUntil == nil {
		t.Fatal("status must report the suspension")
	}
	advance(clk, 8*time.Second)
	if fr.count() != before+1 {
		t.Fatalf("board not repainted after the suspension: %d -> %d", before, fr.count())
	}
	m.Stop()
}
