// Package idle keeps a weather-matched animation on a panel while nothing else
// is using it. Every interval it reads the weather, picks the matching loop
// from an animation set (the seattle-ferry set by default) and uploads it.
//
// It is an idle image, not a pinned scene: after any other write through the
// API (text, frames, gif, clear) it stays off the panel for Hold, and it only
// re-uploads when the chosen loop changed or something else drew over it. A
// Pixoo frame upload takes ~9s, so re-sending an unchanged loop would just
// blank the panel for no reason.
//
// A special condition (meteors, ufo-attack, ...) can be triggered explicitly
// with Trigger. It replaces the forecast condition until it expires or is
// cancelled, but still follows day and night: the variant is picked from the
// current is_day reading on every tick, so a UFO attack that runs past sunset
// switches to its night loop.
//
// Day and night come from the actual sunrise and sunset at the configured
// location (Open-Meteo daily sun times). Run also wakes at each sunrise and
// sunset, so the panel flips within seconds of it rather than at the next
// interval tick.
//
// With SpecialChance > 0, each scheduled tick (not the sunrise/sunset wake-ups)
// has that probability of starting a random special for SpecialDuration.
//
// With Holidays set, a dated holiday condition of the set (christmas,
// independence-day, ...) replaces the forecast for the whole local calendar
// day, still split into its day and night loops. Only an explicit Trigger
// shows over it, and no random special is rolled on a holiday. The local day
// is the location's (the weather reading's UTC offset), or the process's
// local zone before the first reading, and Run also wakes at local midnight
// so a holiday starts and ends on time.
package idle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/weather"
)

// DefaultSpecialDuration applies when Trigger is called with d <= 0.
const DefaultSpecialDuration = 30 * time.Minute

// MaxSpecialDuration bounds a trigger so a forgotten one cannot pin the panel.
const MaxSpecialDuration = 24 * time.Hour

// ErrUnknownCondition is returned by Trigger for a name the set lacks.
var ErrUnknownCondition = errors.New("idle: unknown condition")

// WeatherSource is the slice of weather.Client the loop needs.
type WeatherSource interface {
	Current(ctx context.Context) (weather.Current, error)
}

// Loop drives one panel.
type Loop struct {
	Device   string
	Framer   device.Framer
	Set      *animset.Set
	Weather  WeatherSource
	Interval time.Duration
	Hold     time.Duration
	Log      *slog.Logger
	Now      func() time.Time

	// SpecialChance is the probability (0..1) that a scheduled tick starts a
	// random special. 0 disables it.
	SpecialChance float64
	// SpecialDuration is how long a randomly started special stays up.
	// Default DefaultSpecialDuration.
	SpecialDuration time.Duration
	// Rand returns a float in [0,1); default math/rand/v2.Float64. For tests.
	Rand func() float64
	// Holidays turns on the dated holiday conditions of the set.
	Holidays bool

	// Gate, when set, runs every upload. The panel arbiter uses it to keep
	// the loop off the panel while a bus session owns it (the upload is then
	// refused with panel.ErrNotOwner) and to abandon an upload in flight when
	// a session starts.
	Gate func(ctx context.Context, upload func(context.Context) error) error

	// Delivery, when set, puts each loop on the panel: hosted by URL when
	// configured, frame push otherwise or as the fallback. Nil pushes
	// through Framer directly.
	Delivery *hosted.Deliverer

	// paint serialises Tick, Trigger and Cancel so two uploads never overlap.
	paint sync.Mutex

	mu         sync.Mutex
	lastOther  time.Time // last non-idle write to the device
	holdUntil  time.Time // hold asked for by that write, when longer than Hold
	showing    string    // "<condition>-<tod>" currently on the panel, "" if displaced
	special    string    // triggered condition, "" for none
	specialEnd time.Time
	random     bool             // the active special was rolled, not requested
	reading    *weather.Current // last good weather reading (sun times, is_day)
	delivery   *hosted.Result   // how the last loop reached the panel
}

// Status is the loop's current state, for the API.
type Status struct {
	Device       string     `json:"device"`
	Showing      string     `json:"showing,omitempty"`
	Special      string     `json:"special,omitempty"`
	SpecialUntil *time.Time `json:"special_until,omitempty"`
	// SpecialRandom is true when the active special came from the random roll.
	SpecialRandom bool `json:"special_random,omitempty"`
	// Daylight is "day" or "night" now; NextSunEvent is the next sunrise or
	// sunset the loop will wake for.
	Daylight     string     `json:"daylight,omitempty"`
	NextSunEvent *time.Time `json:"next_sun_event,omitempty"`
	HeldUntil    *time.Time `json:"held_until,omitempty"`
	Specials     []string   `json:"specials"`
	// Holiday is today's holiday (local day at the location), shown unless a
	// special is up. Holidays lists every holiday condition when enabled.
	Holiday  string   `json:"holiday,omitempty"`
	Holidays []string `json:"holidays,omitempty"`
	// Delivery is how the last loop reached the panel: "hosted" (the panel
	// fetched it by URL) or "push" (frame upload). FallbackReason says why a
	// configured hosted play was pushed instead, and HostedBackoffUntil when
	// hosted playback is tried again.
	Delivery           string     `json:"delivery,omitempty"`
	FallbackReason     string     `json:"fallback_reason,omitempty"`
	HostedBackoffUntil *time.Time `json:"hosted_backoff_until,omitempty"`
}

// NoteWrite records that something other than the loop wrote to a device, and
// how long that write wants the panel kept: hold <= 0 means the configured
// Hold, a longer hold is how a pinned image (a Wi-Fi QR code a guest scans)
// stays up. Wire it to httpapi.Server.OnWrite.
func (l *Loop) NoteWrite(name string, hold time.Duration) {
	if name != l.Device {
		return
	}
	l.mu.Lock()
	l.lastOther = l.now()
	l.holdUntil = time.Time{}
	if hold > 0 {
		l.holdUntil = l.lastOther.Add(hold)
	}
	l.showing = ""
	l.mu.Unlock()
}

// heldLocked reports whether another writer still owns the panel: the hold it
// asked for, or the configured hold after its write. Callers hold l.mu.
func (l *Loop) heldLocked(now time.Time) bool {
	if !l.holdUntil.IsZero() {
		return now.Before(l.holdUntil)
	}
	return !l.lastOther.IsZero() && now.Sub(l.lastOther) < l.Hold
}

func (l *Loop) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// sunWakeSlack is how long after a sunrise/sunset the loop wakes, so the
// clock comparison is unambiguously on the new side.
const sunWakeSlack = 5 * time.Second

// Run ticks immediately and then every Interval until ctx ends. Between
// ticks it also wakes at the next sunrise or sunset to switch day/night, and
// at local midnight when holidays are on.
func (l *Loop) Run(ctx context.Context) {
	next := l.now()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		now := l.now()
		if !now.Before(next) {
			l.Tick(ctx)
			next = l.now().Add(l.Interval)
		} else {
			l.SunTick(ctx)
		}
		wake := next
		if sun, ok := l.nextSunEvent(l.now()); ok && sun.Add(sunWakeSlack).Before(wake) {
			wake = sun.Add(sunWakeSlack)
		}
		if mid, ok := l.nextMidnight(l.now()); ok && mid.Add(sunWakeSlack).Before(wake) {
			wake = mid.Add(sunWakeSlack)
		}
		timer.Reset(max(time.Until(wake), time.Second))
	}
}

func (l *Loop) nextSunEvent(at time.Time) (time.Time, bool) {
	l.mu.Lock()
	r := l.reading
	l.mu.Unlock()
	if r == nil {
		return time.Time{}, false
	}
	return r.NextTransition(at)
}

// nextMidnight is the start of the next local day, when holidays are on.
func (l *Loop) nextMidnight(at time.Time) (time.Time, bool) {
	if !l.Holidays || len(l.Set.Holidays()) == 0 {
		return time.Time{}, false
	}
	l.mu.Lock()
	local := l.localLocked(at)
	l.mu.Unlock()
	y, m, d := local.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, local.Location()), true
}

// SunTick is the sunrise/sunset (and midnight) wake-up: a refresh that only
// uploads if the variant changed, and never rolls a random special.
func (l *Loop) SunTick(ctx context.Context) string {
	return l.tick(ctx, false)
}

// Tick performs one scheduled refresh, including the random-special roll.
// It returns the variant shown, or "" if skipped.
func (l *Loop) Tick(ctx context.Context) string {
	return l.tick(ctx, true)
}

func (l *Loop) tick(ctx context.Context, roll bool) string {
	l.paint.Lock()
	defer l.paint.Unlock()
	l.mu.Lock()
	held := l.heldLocked(l.now())
	l.mu.Unlock()
	if held {
		l.Log.Info("idle: panel in use, skipping", "device", l.Device)
		return ""
	}
	if roll {
		l.rollSpecial()
	}
	key, err := l.refresh(ctx, false)
	if errors.Is(err, panel.ErrNotOwner) {
		l.Log.Info("idle: bus session owns the panel, skipping", "device", l.Device)
		return ""
	}
	if err != nil {
		l.Log.Warn("idle: refresh failed", "device", l.Device, "error", err)
		return ""
	}
	return key
}

// Repaint shows the idle content now, ignoring the hold: a bus session that
// just ended hands the panel back with it. An unexpired special is kept.
func (l *Loop) Repaint(ctx context.Context) error {
	l.paint.Lock()
	defer l.paint.Unlock()
	l.mu.Lock()
	l.lastOther = time.Time{}
	l.holdUntil = time.Time{}
	l.mu.Unlock()
	_, err := l.refresh(ctx, true)
	return err
}

// Reading returns the last good weather reading, or nil before the first.
func (l *Loop) Reading() *weather.Current {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.reading == nil {
		return nil
	}
	r := *l.reading
	return &r
}

// Trigger shows a condition (normally a manual special such as "ufo-attack")
// now, for d (DefaultSpecialDuration when d <= 0, capped at
// MaxSpecialDuration). It overrides the hold left by an earlier API write:
// asking for it is the newest write. Ticks keep the condition, switching
// between its day and night variants, until it expires; then the forecast
// condition returns.
func (l *Loop) Trigger(ctx context.Context, condition string, d time.Duration) (string, time.Time, error) {
	if !l.Set.Has(condition) {
		return "", time.Time{}, fmt.Errorf("%w %q (specials: %v)", ErrUnknownCondition, condition, l.Set.Manual())
	}
	if d <= 0 {
		d = DefaultSpecialDuration
	}
	if d > MaxSpecialDuration {
		d = MaxSpecialDuration
	}
	l.paint.Lock()
	defer l.paint.Unlock()
	l.mu.Lock()
	l.special = condition
	l.specialEnd = l.now().Add(d)
	l.random = false
	l.lastOther = time.Time{}
	l.holdUntil = time.Time{}
	end := l.specialEnd
	l.mu.Unlock()
	key, err := l.refresh(ctx, true)
	if err != nil {
		return "", end, err
	}
	l.Log.Info("idle: special triggered", "device", l.Device, "condition", condition, "until", end)
	return key, end, nil
}

// Cancel ends a triggered special and repaints the forecast condition now.
func (l *Loop) Cancel(ctx context.Context) (string, error) {
	l.paint.Lock()
	defer l.paint.Unlock()
	l.mu.Lock()
	l.special = ""
	l.lastOther = time.Time{}
	l.holdUntil = time.Time{}
	l.mu.Unlock()
	return l.refresh(ctx, true)
}

// Status reports what the loop is doing.
func (l *Loop) Status() Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := Status{Device: l.Device, Showing: l.showing, Specials: l.Set.Manual()}
	now := l.now()
	if l.Holidays {
		st.Holidays = l.Set.Holidays()
		st.Holiday = l.holidayLocked(now)
	}
	if l.special != "" && now.Before(l.specialEnd) {
		st.Special = l.special
		end := l.specialEnd
		st.SpecialUntil = &end
		st.SpecialRandom = l.random
	}
	st.Daylight = string(l.timeOfDayLocked(now))
	if l.reading != nil {
		if t, ok := l.reading.NextTransition(now); ok {
			st.NextSunEvent = &t
		}
	}
	if l.heldLocked(now) {
		h := l.lastOther.Add(l.Hold)
		if !l.holdUntil.IsZero() {
			h = l.holdUntil
		}
		st.HeldUntil = &h
	}
	if d := l.delivery; d != nil {
		st.Delivery, st.FallbackReason = string(d.Via), d.Reason
		if now.Before(d.BackoffUntil) {
			until := d.BackoffUntil
			st.HostedBackoffUntil = &until
		}
	}
	return st
}

// refresh picks the condition and time of day and uploads it when it differs
// from what the panel shows (or always, with force). Callers hold l.paint.
func (l *Loop) refresh(ctx context.Context, force bool) (string, error) {
	l.mu.Lock()
	special := l.special
	if special != "" && !l.now().Before(l.specialEnd) {
		l.Log.Info("idle: special expired", "device", l.Device, "condition", special)
		l.special, special = "", ""
	}
	l.mu.Unlock()

	w, werr := l.Weather.Current(ctx)
	l.mu.Lock()
	if werr == nil {
		l.reading = &w
	}
	tod := l.timeOfDayLocked(l.now())
	holiday := l.holidayLocked(l.now())
	l.mu.Unlock()

	var cond string
	switch {
	case special != "":
		cond = special
	case holiday != "":
		cond = holiday
	case werr != nil:
		// No forecast: keep what is showing rather than guess.
		return "", fmt.Errorf("weather: %w", werr)
	default:
		cond = l.Set.Choose(w.WMOCode, w.WindKPH)
	}
	key := cond + "-" + string(tod)

	l.mu.Lock()
	showing := l.showing
	l.mu.Unlock()
	if key == showing && !force {
		return key, nil
	}
	frames, delay, err := l.Set.Frames(cond, tod)
	if err != nil {
		return "", fmt.Errorf("load %s: %w", key, err)
	}
	res := hosted.Result{Via: hosted.ViaPush}
	upload := func(ctx context.Context) error {
		if l.Delivery != nil {
			var err error
			res, err = l.Delivery.Deliver(ctx, hosted.Paint{Frames: frames, Delay: delay})
			return err
		}
		f := frames
		if max := l.Framer.MaxFrames(); max > 0 && len(f) > max {
			f = f[:max]
		}
		return l.Framer.SendFrames(ctx, f, delay)
	}
	if l.Gate != nil {
		err = l.Gate(ctx, upload)
	} else {
		err = upload(ctx)
	}
	if errors.Is(err, panel.ErrNotOwner) {
		l.mu.Lock()
		l.showing = ""
		l.mu.Unlock()
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("upload %s: %w", key, err)
	}
	l.mu.Lock()
	l.delivery = &res
	// A write that landed during the upload wins.
	if !l.heldLocked(l.now()) {
		l.showing = key
	}
	l.mu.Unlock()
	l.Log.Info("idle: showing loop", "device", l.Device, "variant", key, "special", special != "",
		"holiday", holiday != "" && special == "",
		"wmo", w.WMOCode, "wind_kph", w.WindKPH,
		"delivery", res.Via, "fallback_reason", res.Reason, "took", res.Took)
	return key, nil
}

// rollSpecial starts a random manual condition with probability
// SpecialChance, unless a special is already active.
func (l *Loop) rollSpecial() {
	if l.SpecialChance <= 0 {
		return
	}
	specials := l.Set.Manual()
	if len(specials) == 0 {
		return
	}
	rnd := l.Rand
	if rnd == nil {
		rnd = rand.Float64
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.special != "" && now.Before(l.specialEnd) {
		return
	}
	if l.holidayLocked(now) != "" {
		return
	}
	if rnd() >= l.SpecialChance {
		return
	}
	d := l.SpecialDuration
	if d <= 0 {
		d = DefaultSpecialDuration
	}
	l.special = specials[int(rnd()*float64(len(specials)))%len(specials)]
	l.specialEnd = now.Add(d)
	l.random = true
	l.Log.Info("idle: random special", "device", l.Device, "condition", l.special, "until", l.specialEnd)
}

// timeOfDayLocked decides day or night at `at`: the exact sunrise/sunset from
// the last reading when it covers `at`, else that reading's is_day, else the
// local clock (07:00-19:00) when the weather API has never answered.
// Callers hold l.mu.
func (l *Loop) timeOfDayLocked(at time.Time) animset.TimeOfDay {
	var day bool
	switch {
	case l.reading != nil:
		var ok bool
		if day, ok = l.reading.DayAt(at); !ok {
			day = l.reading.IsDay
		}
	default:
		h := at.Hour()
		day = h >= 7 && h < 19
	}
	if day {
		return animset.Day
	}
	return animset.Night
}

// localLocked is `at` on the location's clock: the weather reading's zone, or
// the process's local zone before any reading. Callers hold l.mu.
func (l *Loop) localLocked(at time.Time) time.Time {
	if l.reading != nil && l.reading.Zone != nil {
		return at.In(l.reading.Zone)
	}
	return at.In(time.Local)
}

// holidayLocked is the holiday of the local day at `at`, or "" when there is
// none or holidays are off. Callers hold l.mu.
func (l *Loop) holidayLocked(at time.Time) string {
	if !l.Holidays {
		return ""
	}
	h, _ := l.Set.HolidayOn(l.localLocked(at))
	return h
}
