package panel

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type fakeIdle struct {
	mu       sync.Mutex
	repaints int
	done     chan struct{}
}

func (f *fakeIdle) Repaint(context.Context) error {
	f.mu.Lock()
	f.repaints++
	f.mu.Unlock()
	if f.done != nil {
		f.done <- struct{}{}
	}
	return nil
}

func newArb() (*Arbiter, *clock, *fakeIdle) {
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	fi := &fakeIdle{done: make(chan struct{}, 4)}
	return &Arbiter{Device: "p", Idle: fi, Now: clk.Now}, clk, fi
}

func paints(a *Arbiter, who Owner) bool {
	return a.Paint(context.Background(), who, func(context.Context) error { return nil }) == nil
}

func TestOwnerResolution(t *testing.T) {
	a, clk, _ := newArb()
	// idle only
	if a.Owner() != OwnerIdle || !paints(a, OwnerIdle) || paints(a, OwnerSession) {
		t.Fatal("no session: idle owns the panel")
	}
	// session beats idle
	a.StartSession("home", clk.Now().Add(15*time.Minute), nil)
	if a.Owner() != OwnerSession || paints(a, OwnerIdle) || !paints(a, OwnerSession) {
		t.Fatal("session must beat idle")
	}
	// transient beats session (and does not block idle, which keeps its own hold)
	_ = a.Transient(context.Background(), 20*time.Second, func(context.Context) error { return nil })
	if a.Owner() != OwnerTransient || paints(a, OwnerSession) {
		t.Fatal("transient must beat the session")
	}
	clk.Add(21 * time.Second)
	if a.Owner() != OwnerSession || !paints(a, OwnerSession) {
		t.Fatal("session resumes after the suspension")
	}
	// transient without a session leaves idle painting (idle's own hold rules)
	a.EndSession(false)
	_ = a.Transient(context.Background(), 0, func(context.Context) error { return nil })
	if !paints(a, OwnerIdle) {
		t.Fatal("arbiter must not block idle on transient writes")
	}
	if st := a.Status(); st.TransientUntil == nil || !st.TransientUntil.Equal(clk.Now().Add(DefaultSuspension)) {
		t.Fatalf("default suspension: %+v", st)
	}
}

func TestStartSessionAbandonsIdleUpload(t *testing.T) {
	a, clk, _ := newArb()
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- a.Paint(context.Background(), OwnerIdle, func(ctx context.Context) error {
			close(started)
			<-ctx.Done() // a long upload that honours cancellation
			return ctx.Err()
		})
	}()
	<-started
	a.StartSession("home", clk.Now().Add(time.Minute), nil)
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("idle upload ended with %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("idle upload was not abandoned")
	}
	if !paints(a, OwnerSession) {
		t.Fatal("session paints after the abandoned upload")
	}
}

func TestStartLiftsSuspensionAndReplaces(t *testing.T) {
	a, clk, _ := newArb()
	_ = a.Transient(context.Background(), time.Minute, func(context.Context) error { return nil })
	stopped := 0
	a.StartSession("home", clk.Now().Add(time.Minute), func() { stopped++ })
	if a.Owner() != OwnerSession {
		t.Fatal("an explicit start takes the panel during a suspension")
	}
	tok := a.StartSession("work", clk.Now().Add(time.Minute), nil)
	if stopped != 1 || a.Status().Session.Board != "work" {
		t.Fatalf("replace: stopped=%d status=%+v", stopped, a.Status())
	}
	if a.EndSessionIf(tok-1, true) {
		t.Fatal("a stale token must not end the replacement")
	}
}

func TestEndHandsBack(t *testing.T) {
	a, clk, fi := newArb()
	a.StartSession("home", clk.Now().Add(time.Minute), nil)
	if !a.EndSession(true) {
		t.Fatal("no session ended")
	}
	select {
	case <-fi.done:
	case <-time.After(time.Second):
		t.Fatal("idle loop was not repainted")
	}
	// Ending during a transient suspension does not paint over the write.
	a.StartSession("home", clk.Now().Add(time.Minute), nil)
	_ = a.Transient(context.Background(), time.Minute, func(context.Context) error { return nil })
	a.EndSession(true)
	select {
	case <-fi.done:
		t.Fatal("hand back painted over a transient write")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestNoIdleClears(t *testing.T) {
	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	cleared := make(chan struct{}, 1)
	a := &Arbiter{Device: "p", Now: clk.Now, Clear: func(context.Context) error { cleared <- struct{}{}; return nil }}
	a.StartSession("home", clk.Now().Add(time.Minute), nil)
	a.EndSession(true)
	select {
	case <-cleared:
	case <-time.After(time.Second):
		t.Fatal("panel without an idle loop was not cleared")
	}
}

func TestClearEndsSessionWithoutHandBack(t *testing.T) {
	a, clk, fi := newArb()
	stopped := false
	a.StartSession("home", clk.Now().Add(time.Minute), func() { stopped = true })
	ran := false
	_ = a.ClearWrite(context.Background(), func(context.Context) error { ran = true; return nil })
	if !ran || !stopped || a.Status().Session != nil {
		t.Fatalf("clear: ran=%v stopped=%v status=%+v", ran, stopped, a.Status())
	}
	select {
	case <-fi.done:
		t.Fatal("clear must not hand back to idle")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestTransientWaitsForInFlightPaint(t *testing.T) {
	a, clk, _ := newArb()
	a.StartSession("home", clk.Now().Add(time.Minute), nil)
	var order []string
	var mu sync.Mutex
	rec := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	inPaint := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = a.Paint(context.Background(), OwnerSession, func(context.Context) error {
			close(inPaint)
			<-release
			rec("session")
			return nil
		})
	}()
	<-inPaint
	done := make(chan struct{})
	go func() {
		_ = a.Transient(context.Background(), time.Minute, func(context.Context) error { rec("text"); return nil })
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	<-done
	// A session paint queued after the text must not land.
	if paints(a, OwnerSession) {
		t.Fatal("session painted over the text")
	}
	if len(order) != 2 || order[0] != "session" || order[1] != "text" {
		t.Fatalf("order %v: uploads must not interleave", order)
	}
}
