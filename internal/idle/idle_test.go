package idle

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/weather"
)

type fakeWeather struct{ cur weather.Current }

func (f *fakeWeather) Current(context.Context) (weather.Current, error) { return f.cur, nil }

type fakeFramer struct{ uploads int }

func (f *fakeFramer) Size() (int, int) { return 64, 64 }
func (f *fakeFramer) MaxFrames() int   { return 40 }
func (f *fakeFramer) SendFrames(context.Context, []device.Frame, int) error {
	f.uploads++
	return nil
}

func TestTick(t *testing.T) {
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_000_000, 0)
	w := &fakeWeather{cur: weather.Current{WMOCode: 61, IsDay: true}}
	fr := &fakeFramer{}
	l := &Loop{Device: "pixoo-64", Framer: fr, Set: set, Weather: w,
		Interval: 15 * time.Minute, Hold: 5 * time.Minute,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	ctx := context.Background()

	if got := l.Tick(ctx); got != "rain-day" || fr.uploads != 1 {
		t.Fatalf("first tick = %q uploads %d", got, fr.uploads)
	}
	if l.Tick(ctx); fr.uploads != 1 {
		t.Fatalf("unchanged weather re-uploaded")
	}
	w.cur = weather.Current{WMOCode: 0, WindKPH: 50, IsDay: false}
	if got := l.Tick(ctx); got != "windy-night" || fr.uploads != 2 {
		t.Fatalf("windy tick = %q uploads %d", got, fr.uploads)
	}
	l.NoteWrite("pixoo-64")
	if got := l.Tick(ctx); got != "" || fr.uploads != 2 {
		t.Fatalf("held tick = %q uploads %d", got, fr.uploads)
	}
	now = now.Add(6 * time.Minute)
	if got := l.Tick(ctx); got != "windy-night" || fr.uploads != 3 {
		t.Fatalf("after hold = %q uploads %d", got, fr.uploads)
	}
}
