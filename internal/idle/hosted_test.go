package idle

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
	"github.com/csubj/displays/internal/weather"
)

// fetchingPanel acknowledges a play and, when fetch is on, downloads the URL
// like the Pixoo does.
type fetchingPanel struct{ fetch bool }

func (p *fetchingPanel) PlayGIF(_ context.Context, g device.GIF) error {
	if p.fetch {
		go func() {
			if resp, err := http.Get(g.URL); err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()
	}
	return nil
}

func hostedLoop(t *testing.T, fetch bool) (*Loop, *fakeFramer) {
	t.Helper()
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	store := &hosted.Store{}
	mux := http.NewServeMux()
	mux.Handle(hosted.Pattern, hosted.Handler(store))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	now := time.Unix(1_000_000, 0)
	fr := &fakeFramer{}
	l := &Loop{Device: "pixoo-64", Framer: fr, Set: set,
		Weather:  &fakeWeather{cur: weather.Current{WMOCode: 61, IsDay: true}},
		Interval: 15 * time.Minute, Hold: 5 * time.Minute,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	l.Delivery = &hosted.Deliverer{Device: "pixoo-64", Framer: fr, Player: &fetchingPanel{fetch: fetch},
		Store: store, BaseURL: srv.URL, ConfirmTimeout: 300 * time.Millisecond, Now: l.Now}
	return l, fr
}

func TestTickHosted(t *testing.T) {
	l, fr := hostedLoop(t, true)
	if got := l.Tick(context.Background()); got != "rain-day" {
		t.Fatalf("tick = %q", got)
	}
	if fr.uploads != 0 {
		t.Errorf("%d frame uploads, want none for a hosted paint", fr.uploads)
	}
	st := l.Status()
	if st.Showing != "rain-day" || st.Delivery != "hosted" || st.FallbackReason != "" || st.HostedBackoffUntil != nil {
		t.Fatalf("status %+v", st)
	}
}

func TestTickHostedFallback(t *testing.T) {
	l, fr := hostedLoop(t, false)
	if got := l.Tick(context.Background()); got != "rain-day" {
		t.Fatalf("tick = %q", got)
	}
	if fr.uploads != 1 {
		t.Errorf("%d frame uploads, want the fallback push", fr.uploads)
	}
	st := l.Status()
	if st.Showing != "rain-day" || st.Delivery != "push" || st.FallbackReason != hosted.ReasonFetchTimeout ||
		st.HostedBackoffUntil == nil || !st.HostedBackoffUntil.Equal(l.Now().Add(hosted.DefaultBackoff)) {
		t.Fatalf("status %+v", st)
	}
}

func TestTickPushOnlyStatus(t *testing.T) {
	l, fr := hostedLoop(t, true)
	l.Delivery = nil
	l.Tick(context.Background())
	if st := l.Status(); fr.uploads != 1 || st.Delivery != "push" || st.FallbackReason != "" {
		t.Fatalf("uploads %d status %+v", fr.uploads, st)
	}
}
