package idle

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/panel"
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
	l.NoteWrite("pixoo-64", 0)
	if got := l.Tick(ctx); got != "" || fr.uploads != 2 {
		t.Fatalf("held tick = %q uploads %d", got, fr.uploads)
	}
	now = now.Add(6 * time.Minute)
	if got := l.Tick(ctx); got != "windy-night" || fr.uploads != 3 {
		t.Fatalf("after hold = %q uploads %d", got, fr.uploads)
	}
}

// TestLongHold covers a write that asks to keep the panel longer than the
// configured hold, which is how a pinned QR code survives the idle loop.
func TestLongHold(t *testing.T) {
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

	l.NoteWrite("pixoo-64", time.Hour)
	if st := l.Status(); st.HeldUntil == nil || !st.HeldUntil.Equal(now.Add(time.Hour)) {
		t.Fatalf("status held until %v, want %v", st.HeldUntil, now.Add(time.Hour))
	}
	now = now.Add(30 * time.Minute)
	if got := l.Tick(ctx); got != "" || fr.uploads != 0 {
		t.Fatalf("tick inside the requested hold = %q uploads %d", got, fr.uploads)
	}
	now = now.Add(31 * time.Minute)
	if got := l.Tick(ctx); got != "rain-day" || fr.uploads != 1 {
		t.Fatalf("tick after the requested hold = %q uploads %d", got, fr.uploads)
	}

	// A write with no hold falls back to the configured one.
	l.NoteWrite("pixoo-64", 0)
	if st := l.Status(); st.HeldUntil == nil || !st.HeldUntil.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("status held until %v, want %v", st.HeldUntil, now.Add(5*time.Minute))
	}
	// Repaint ignores the hold.
	if err := l.Repaint(ctx); err != nil {
		t.Fatal(err)
	}
	if st := l.Status(); st.HeldUntil != nil {
		t.Fatalf("repaint left a hold: %v", st.HeldUntil)
	}
}

type recFramer struct {
	fakeFramer
	got [][]device.Frame
}

func (f *recFramer) SendFrames(_ context.Context, fr []device.Frame, _ int) error {
	f.uploads++
	f.got = append(f.got, fr)
	return nil
}

func TestSpecials(t *testing.T) {
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"meteors", "lake-of-fire", "ufo-attack", "kraken", "rubber-duck",
		"rainier-eruption", "ghost-ferry", "frog-rain"}
	if got := set.Manual(); len(got) != len(want) {
		t.Fatalf("manual conditions = %v, want %v", got, want)
	}
	// No forecast reading ever lands on a special.
	for code := 0; code < 100; code++ {
		for _, wind := range []float64{0, 100} {
			if c := set.Choose(code, wind); set.IsManual(c) {
				t.Fatalf("Choose(%d, %v) = special %q", code, wind, c)
			}
		}
	}
	for _, name := range want {
		for _, tod := range []animset.TimeOfDay{animset.Day, animset.Night} {
			fr, _, err := set.Frames(name, tod)
			if err != nil || len(fr) != 40 {
				t.Fatalf("%s-%s: %d frames, %v", name, tod, len(fr), err)
			}
		}
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w := &fakeWeather{cur: weather.Current{WMOCode: 3, IsDay: true}}
	fr := &recFramer{}
	l := &Loop{Device: "pixoo-64", Framer: fr, Set: set, Weather: w,
		Interval: 15 * time.Minute, Hold: 5 * time.Minute,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	ctx := context.Background()

	if _, _, err := l.Trigger(ctx, "sharknado", time.Minute); err == nil {
		t.Fatal("unknown special accepted")
	}
	// A trigger paints immediately, even inside a hold.
	l.NoteWrite("pixoo-64", 0)
	key, until, err := l.Trigger(ctx, "ufo-attack", 45*time.Minute)
	if err != nil || key != "ufo-attack-day" || !until.Equal(now.Add(45*time.Minute)) {
		t.Fatalf("trigger = %q %v %v", key, until, err)
	}
	if st := l.Status(); st.Special != "ufo-attack" || st.HeldUntil != nil {
		t.Fatalf("status %+v", st)
	}
	// Sunset during the special: the next tick switches to the night loop.
	now = now.Add(15 * time.Minute)
	w.cur.IsDay = false
	if got := l.Tick(ctx); got != "ufo-attack-night" {
		t.Fatalf("tick after sunset = %q", got)
	}
	day, _, _ := set.Frames("ufo-attack", animset.Day)
	if string(fr.got[len(fr.got)-1][0].Pixels) == string(day[0].Pixels) {
		t.Fatal("night tick uploaded the day frames")
	}
	// Expiry: back to the forecast.
	now = now.Add(31 * time.Minute)
	if got := l.Tick(ctx); got != "cloudy-night" {
		t.Fatalf("tick after expiry = %q", got)
	}
	// Cancel repaints the forecast at once.
	if _, _, err := l.Trigger(ctx, "kraken", 0); err != nil {
		t.Fatal(err)
	}
	if got, err := l.Cancel(ctx); err != nil || got != "cloudy-night" {
		t.Fatalf("cancel = %q %v", got, err)
	}
}

func TestSunTimesDriveDayNight(t *testing.T) {
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	rise := time.Date(2026, 12, 3, 15, 42, 0, 0, time.UTC) // 07:42 PST
	set1 := time.Date(2026, 12, 4, 0, 18, 0, 0, time.UTC)  // 16:18 PST
	sun := []weather.Sun{{Rise: rise.Add(-24 * time.Hour), Set: set1.Add(-24 * time.Hour)},
		{Rise: rise, Set: set1}, {Rise: rise.Add(24 * time.Hour), Set: set1.Add(24 * time.Hour)}}
	now := set1.Add(-2 * time.Minute)
	// is_day lags (Open-Meteo reports it per 15-min slot); the sun times win.
	w := &fakeWeather{cur: weather.Current{WMOCode: 0, IsDay: false, Sun: sun}}
	fr := &fakeFramer{}
	l := &Loop{Device: "pixoo-64", Framer: fr, Set: set, Weather: w, Interval: 15 * time.Minute,
		Hold: 5 * time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now }}
	ctx := context.Background()
	if got := l.Tick(ctx); got != "clear-day" {
		t.Fatalf("2 min before sunset = %q", got)
	}
	if next, ok := l.nextSunEvent(now); !ok || !next.Equal(set1) {
		t.Fatalf("next sun event = %v %v", next, ok)
	}
	now = set1.Add(sunWakeSlack)
	if got := l.SunTick(ctx); got != "clear-night" || fr.uploads != 2 {
		t.Fatalf("at sunset = %q uploads %d", got, fr.uploads)
	}
	if st := l.Status(); st.Daylight != "night" || st.NextSunEvent == nil || !st.NextSunEvent.Equal(sun[2].Rise) {
		t.Fatalf("status %+v", st)
	}
}

func TestRandomSpecial(t *testing.T) {
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	rolls := []float64{}
	next := func() float64 { r := rolls[0]; rolls = rolls[1:]; return r }
	w := &fakeWeather{cur: weather.Current{WMOCode: 3, IsDay: true}}
	l := &Loop{Device: "pixoo-64", Framer: &fakeFramer{}, Set: set, Weather: w, Interval: 15 * time.Minute,
		Hold: 5 * time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now }, SpecialChance: 0.05, SpecialDuration: 20 * time.Minute, Rand: next}
	ctx := context.Background()

	rolls = []float64{0.5} // miss
	if got := l.Tick(ctx); got != "cloudy-day" {
		t.Fatalf("miss = %q", got)
	}
	rolls = []float64{0.01, 0.30} // hit; 0.30 * 8 specials -> index 2 = ufo-attack
	if got := l.Tick(ctx); got != "ufo-attack-day" {
		t.Fatalf("hit = %q", got)
	}
	if st := l.Status(); !st.SpecialRandom || !st.SpecialUntil.Equal(now.Add(20*time.Minute)) {
		t.Fatalf("status %+v", st)
	}
	// Active special: no roll consumed (an empty rolls slice would panic).
	now = now.Add(15 * time.Minute)
	if got := l.Tick(ctx); got != "ufo-attack-day" {
		t.Fatalf("during = %q", got)
	}
	// Sun wake-ups never roll.
	now = now.Add(10 * time.Minute)
	if got := l.SunTick(ctx); got != "cloudy-day" {
		t.Fatalf("after expiry = %q", got)
	}
	l.SpecialChance = 0
	if got := l.Tick(ctx); got != "cloudy-day" {
		t.Fatalf("disabled = %q", got)
	}
}

func TestGateSkipsAndRepaint(t *testing.T) {
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_000_000, 0)
	w := &fakeWeather{cur: weather.Current{WMOCode: 61, IsDay: true}}
	fr := &fakeFramer{}
	sessionActive := true
	l := &Loop{Device: "pixoo-64", Framer: fr, Set: set, Weather: w,
		Interval: 15 * time.Minute, Hold: 5 * time.Minute,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now },
		Gate: func(ctx context.Context, up func(context.Context) error) error {
			if sessionActive {
				return panel.ErrNotOwner
			}
			return up(ctx)
		}}
	ctx := context.Background()
	if got := l.Tick(ctx); got != "" || fr.uploads != 0 {
		t.Fatalf("tick during a session = %q uploads %d", got, fr.uploads)
	}
	if r := l.Reading(); r == nil || r.WMOCode != 61 {
		t.Fatalf("reading %+v: the loop keeps reading the weather during a session", r)
	}
	// The session ends inside a hold left by an earlier write: Repaint still
	// paints, and keeps an unexpired special.
	sessionActive = false
	if _, _, err := l.Trigger(ctx, "ufo-attack", 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	l.NoteWrite("pixoo-64", 0)
	if err := l.Repaint(ctx); err != nil {
		t.Fatal(err)
	}
	if st := l.Status(); st.Showing != "ufo-attack-day" || fr.uploads != 2 {
		t.Fatalf("after repaint %+v uploads %d", st, fr.uploads)
	}
}

func TestHolidays(t *testing.T) {
	set, err := animset.Load(assets.Animations, assets.SeattleFerry)
	if err != nil {
		t.Fatal(err)
	}
	pst := time.FixedZone("PST", -8*3600)
	// 23:30 PST on Dec 24 is already Dec 25 in UTC: the location's day counts.
	now := time.Date(2026, 12, 23, 23, 30, 0, 0, pst)
	w := &fakeWeather{cur: weather.Current{WMOCode: 3, IsDay: false, Zone: pst}}
	fr := &fakeFramer{}
	rolls := []float64{}
	next := func() float64 { r := rolls[0]; rolls = rolls[1:]; return r }
	l := &Loop{Device: "pixoo-64", Framer: fr, Set: set, Weather: w, Interval: 15 * time.Minute,
		Hold: 5 * time.Minute, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return now }, Holidays: true, SpecialChance: 0.5, Rand: next}
	ctx := context.Background()

	rolls = []float64{0.9} // Dec 23: an ordinary day, the roll misses
	if got := l.Tick(ctx); got != "cloudy-night" {
		t.Fatalf("Dec 23 = %q", got)
	}
	if mid, ok := l.nextMidnight(now); !ok || !mid.Equal(time.Date(2026, 12, 24, 0, 0, 0, 0, pst)) {
		t.Fatalf("next midnight = %v %v", mid, ok)
	}
	// The midnight wake-up flips to the holiday; no roll happens on a holiday
	// (an empty rolls slice would panic).
	now = time.Date(2026, 12, 24, 0, 0, 5, 0, pst)
	if got := l.SunTick(ctx); got != "christmas-night" {
		t.Fatalf("Dec 24 00:00 = %q", got)
	}
	w.cur.IsDay = true
	if got := l.Tick(ctx); got != "christmas-day" {
		t.Fatalf("Dec 24 day = %q", got)
	}
	if st := l.Status(); st.Holiday != "christmas" || len(st.Holidays) != 8 {
		t.Fatalf("status %+v", st)
	}
	// A trigger still shows over the holiday, and the holiday comes back.
	if key, _, err := l.Trigger(ctx, "kraken", 10*time.Minute); err != nil || key != "kraken-day" {
		t.Fatalf("trigger = %q %v", key, err)
	}
	now = now.Add(11 * time.Minute)
	if got := l.Tick(ctx); got != "christmas-day" {
		t.Fatalf("after the special = %q", got)
	}
	// No weather: a holiday still paints.
	l.Weather = failingWeather{}
	l.NoteWrite("pixoo-64", 0)
	now = now.Add(6 * time.Minute)
	if got := l.Tick(ctx); got != "christmas-day" {
		t.Fatalf("holiday without weather = %q", got)
	}
	l.Weather = w
	// Dec 26: back to the weather.
	now = time.Date(2026, 12, 26, 9, 0, 0, 0, pst)
	rolls = []float64{0.9}
	if got := l.Tick(ctx); got != "cloudy-day" {
		t.Fatalf("Dec 26 = %q", got)
	}
	// Holidays off: the forecast wins on the day itself.
	l.Holidays = false
	now = time.Date(2027, 7, 4, 12, 0, 0, 0, pst)
	rolls = []float64{0.9}
	if got := l.Tick(ctx); got != "cloudy-day" {
		t.Fatalf("July 4 with holidays off = %q", got)
	}
	if _, ok := l.nextMidnight(now); ok {
		t.Fatal("midnight wake-up with holidays off")
	}
}

type failingWeather struct{}

func (failingWeather) Current(context.Context) (weather.Current, error) {
	return weather.Current{}, errors.New("offline")
}
