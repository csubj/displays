package bussession

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
)

type fetchingPanel struct {
	mu    sync.Mutex
	fetch bool
	plays int
}

func (p *fetchingPanel) PlayGIF(_ context.Context, g device.GIF) error {
	p.mu.Lock()
	p.plays++
	fetch := p.fetch
	p.mu.Unlock()
	if fetch {
		go func() {
			if resp, err := http.Get(g.URL); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()
	}
	return nil
}

func (p *fetchingPanel) count() int { p.mu.Lock(); defer p.mu.Unlock(); return p.plays }

// withDelivery attaches a Deliverer whose own clock steps 750 ms per reading
// and ignores the session clock, so a hosted paint measures Took = 750 ms.
func withDelivery(t *testing.T, m *Manager, clk *fakeClock, fetch bool) *fetchingPanel {
	t.Helper()
	store := &hosted.Store{}
	mux := http.NewServeMux()
	mux.Handle(hosted.Pattern, hosted.Handler(store))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	var mu sync.Mutex
	var steps time.Duration
	base := clk.Now()
	p := &fetchingPanel{fetch: fetch}
	m.Delivery = &hosted.Deliverer{Device: m.Device, Framer: m.Framer, Player: p, Store: store,
		BaseURL: srv.URL, ConfirmTimeout: 100 * time.Millisecond,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			steps += 750 * time.Millisecond
			return base.Add(steps)
		}}
	return p
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for range 400 {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

func TestSessionPaintsHosted(t *testing.T) {
	m, clk, _, fr, _ := setup(t)
	p := withDelivery(t, m, clk, true)
	if _, err := m.Start("home", 0); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	advance(clk, 3*time.Second)
	waitFor(t, func() bool { return m.Status().Delivery != "" })
	st := m.Status()
	if st.Delivery != "hosted" || st.FallbackReason != "" || st.LastPaint == nil {
		t.Fatalf("status %+v", st)
	}
	if fr.count() != 0 || p.count() != 1 {
		t.Fatalf("%d pushes, %d plays; want a hosted paint only", fr.count(), p.count())
	}
	m.mu.Lock()
	est := m.cur.upload.Get()
	m.mu.Unlock()
	// Seeded at (3+20) x 200 ms = 4.6 s; one hosted paint of 750 ms halves
	// the gap: (4.6 s + 0.75 s) / 2.
	if want := (4600*time.Millisecond + 750*time.Millisecond) / 2; est != want {
		t.Errorf("upload estimate %v, want %v (Took of the hosted paint)", est, want)
	}
}

func TestSessionHostedFallbackKeepsPainting(t *testing.T) {
	m, clk, _, fr, _ := setup(t)
	p := withDelivery(t, m, clk, false)
	if _, err := m.Start("home", 0); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	advance(clk, 3*time.Second)
	waitFor(t, func() bool { return fr.count() == 1 })
	st := m.Status()
	if st.Delivery != "push" || st.FallbackReason != hosted.ReasonFetchTimeout || st.HostedBackoffUntil == nil || st.LastError != "" {
		t.Fatalf("status %+v", st)
	}
	// Later paints inside the back-off are pushed without another play.
	advance(clk, 3*time.Minute)
	waitFor(t, func() bool { return fr.count() >= 2 })
	if p.count() != 1 {
		t.Errorf("%d plays during the back-off, want 1", p.count())
	}
	if !m.Status().Active {
		t.Error("session stopped after a hosted failure")
	}
}
