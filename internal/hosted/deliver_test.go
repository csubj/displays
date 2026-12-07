package hosted_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
)

type framer struct {
	mu     sync.Mutex
	pushes [][]device.Frame
	max    int
}

func (f *framer) Size() (int, int) { return 64, 64 }
func (f *framer) MaxFrames() int   { return f.max }
func (f *framer) SendFrames(_ context.Context, frames []device.Frame, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, frames)
	return nil
}
func (f *framer) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.pushes) }

// panel plays a URL the way the Pixoo does: acknowledge, then (if fetch is
// on) download it with a plain GET.
type panel struct {
	mu    sync.Mutex
	fetch bool
	err   error
	urls  []string
}

func (p *panel) PlayGIF(_ context.Context, g device.GIF) error {
	p.mu.Lock()
	p.urls = append(p.urls, g.URL)
	fetch, err := p.fetch, p.err
	p.mu.Unlock()
	if err != nil {
		return err
	}
	if fetch {
		go func() {
			resp, err := http.Get(g.URL)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()
	}
	return nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
func newClock() *clock               { return &clock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)} }
func solid(r, g, b byte, n int) []device.Frame {
	out := make([]device.Frame, n)
	for i := range out {
		out[i] = frame(func(x, y int) (byte, byte, byte) {
			if x == i {
				return 255, 255, 255
			}
			return r, g, b
		})
	}
	return out
}

func setup(t *testing.T, fetch bool) (*hosted.Deliverer, *framer, *panel, *clock) {
	t.Helper()
	store := &hosted.Store{}
	mux := http.NewServeMux()
	mux.Handle(hosted.Pattern, hosted.Handler(store))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f, p, c := &framer{max: 40}, &panel{fetch: fetch}, newClock()
	d := &hosted.Deliverer{Device: "pixoo-64", Framer: f, Player: p, Store: store,
		BaseURL: srv.URL, ConfirmTimeout: 200 * time.Millisecond, Backoff: 10 * time.Minute, Now: c.Now}
	return d, f, p, c
}

func TestDeliverHostedWhenFetched(t *testing.T) {
	d, f, p, _ := setup(t, true)
	res, err := d.Deliver(context.Background(), hosted.Paint{Frames: solid(0, 0, 40, 3), Delay: 100})
	if err != nil {
		t.Fatal(err)
	}
	if res.Via != hosted.ViaHosted || res.Reason != "" || !res.BackoffUntil.IsZero() {
		t.Fatalf("result %+v, want hosted", res)
	}
	if f.count() != 0 {
		t.Error("frames were pushed although the panel fetched")
	}
	if !strings.Contains(p.urls[0], "/hosted/pixoo-64/") || !strings.HasSuffix(p.urls[0], ".gif?n=1") {
		t.Errorf("url %q", p.urls[0])
	}
	// The same animation again needs a fresh URL and a fresh fetch.
	if res, _ := d.Deliver(context.Background(), hosted.Paint{Frames: solid(0, 0, 40, 3), Delay: 100}); res.Via != hosted.ViaHosted {
		t.Fatalf("second play %+v", res)
	}
	if p.urls[0] == p.urls[1] {
		t.Errorf("repeat play reused URL %q", p.urls[1])
	}
}

func TestDeliverFallbackAndBackoff(t *testing.T) {
	d, f, p, c := setup(t, false)
	paint := hosted.Paint{Frames: solid(0, 0, 40, 3), Delay: 100}

	res, err := d.Deliver(context.Background(), paint)
	if err != nil {
		t.Fatal(err)
	}
	if res.Via != hosted.ViaPush || res.Reason != hosted.ReasonFetchTimeout || !res.BackoffUntil.Equal(c.Now().Add(10*time.Minute)) {
		t.Fatalf("result %+v, want push / fetch timeout / back-off 10m", res)
	}
	if f.count() != 1 {
		t.Fatalf("%d pushes, want the fallback push", f.count())
	}

	// Inside the back-off: straight to push, the player is not called.
	c.Add(5 * time.Minute)
	res, _ = d.Deliver(context.Background(), paint)
	if res.Via != hosted.ViaPush || res.Reason != hosted.ReasonFetchTimeout || len(p.urls) != 1 || f.count() != 2 {
		t.Fatalf("in back-off: %+v, %d plays, %d pushes", res, len(p.urls), f.count())
	}

	// After the back-off, with the panel fetching again: hosted, reason cleared.
	c.Add(6 * time.Minute)
	p.mu.Lock()
	p.fetch = true
	p.mu.Unlock()
	res, _ = d.Deliver(context.Background(), paint)
	if res.Via != hosted.ViaHosted || res.Reason != "" || !res.BackoffUntil.IsZero() || f.count() != 2 {
		t.Fatalf("after back-off: %+v, %d pushes", res, f.count())
	}
}

func TestDeliverPlayErrorFallsBack(t *testing.T) {
	d, f, p, _ := setup(t, true)
	p.err = errors.New("connection refused")
	res, err := d.Deliver(context.Background(), hosted.Paint{Frames: solid(1, 2, 3, 2), Delay: 100})
	if err != nil || res.Via != hosted.ViaPush || !strings.HasPrefix(res.Reason, "play: ") || res.BackoffUntil.IsZero() || f.count() != 1 {
		t.Fatalf("result %+v err %v pushes %d", res, err, f.count())
	}
}

func TestDeliverTooManyColoursNoBackoff(t *testing.T) {
	d, f, p, _ := setup(t, true)
	noisy := frame(func(x, y int) (byte, byte, byte) {
		i := (y*64 + x) % 343
		return byte(i % 7 * 40), byte(i / 7 % 7 * 40), byte(i / 49 * 40)
	})
	res, _ := d.Deliver(context.Background(), hosted.Paint{Frames: []device.Frame{noisy}, Delay: 100})
	if res.Via != hosted.ViaPush || res.Reason != hosted.ReasonTooManyColors || !res.BackoffUntil.IsZero() || f.count() != 1 || len(p.urls) != 0 {
		t.Fatalf("result %+v", res)
	}
	// The next, ordinary paint is still hosted.
	if res, _ := d.Deliver(context.Background(), hosted.Paint{Frames: solid(0, 0, 0, 2), Delay: 100}); res.Via != hosted.ViaHosted {
		t.Fatalf("next paint %+v, want hosted", res)
	}
}

func TestDeliverURLTooLong(t *testing.T) {
	d, f, p, _ := setup(t, true)
	d.BaseURL = "http://displays.hcf/" + strings.Repeat("x", 250)
	res, _ := d.Deliver(context.Background(), hosted.Paint{Frames: solid(0, 0, 0, 1), Delay: 100})
	if res.Via != hosted.ViaPush || res.Reason != hosted.ReasonURLTooLong || len(p.urls) != 0 || f.count() != 1 {
		t.Fatalf("result %+v plays %d", res, len(p.urls))
	}
}

func TestDeliverPushOnlyWithoutBaseURL(t *testing.T) {
	d, f, p, _ := setup(t, true)
	d.BaseURL = ""
	f.max = 2
	res, _ := d.Deliver(context.Background(), hosted.Paint{Frames: solid(0, 0, 0, 5), Delay: 100})
	if res.Via != hosted.ViaPush || res.Reason != "" || len(p.urls) != 0 {
		t.Fatalf("result %+v, plays %d", res, len(p.urls))
	}
	if got := len(f.pushes[0]); got != 2 {
		t.Errorf("pushed %d frames, want the device limit 2", got)
	}
}

func TestDeliverCancelledAbandons(t *testing.T) {
	d, f, _, _ := setup(t, false)
	d.ConfirmTimeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	if _, err := d.Deliver(ctx, hosted.Paint{Frames: solid(0, 0, 0, 1), Delay: 100}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	if f.count() != 0 {
		t.Error("an abandoned paint was pushed")
	}
}
