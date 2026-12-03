// Package idle keeps a weather-matched animation on a panel while nothing else
// is using it. Every interval it reads the weather, picks the matching loop
// from an animation set (the seattle-ferry set by default) and uploads it.
//
// It is an idle image, not a pinned scene: after any other write through the
// API (text, frames, gif, clear) it stays off the panel for Hold, and it only
// re-uploads when the chosen loop changed or something else drew over it. A
// Pixoo frame upload takes ~9s, so re-sending an unchanged loop would just
// blank the panel for no reason.
package idle

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/weather"
)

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

	mu        sync.Mutex
	lastOther time.Time // last non-idle write to the device
	showing   string    // "<condition>-<tod>" currently on the panel, "" if displaced
}

// NoteWrite records that something other than the loop wrote to a device.
// Wire it to httpapi.Server.OnWrite.
func (l *Loop) NoteWrite(name string) {
	if name != l.Device {
		return
	}
	l.mu.Lock()
	l.lastOther = l.now()
	l.showing = ""
	l.mu.Unlock()
}

func (l *Loop) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Run ticks immediately and then every Interval until ctx ends.
func (l *Loop) Run(ctx context.Context) {
	t := time.NewTicker(l.Interval)
	defer t.Stop()
	for {
		l.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick performs one refresh. It returns the variant shown, or "" if skipped.
func (l *Loop) Tick(ctx context.Context) string {
	l.mu.Lock()
	held := !l.lastOther.IsZero() && l.now().Sub(l.lastOther) < l.Hold
	showing := l.showing
	l.mu.Unlock()
	if held {
		l.Log.Info("idle: panel in use, skipping", "device", l.Device)
		return ""
	}

	w, err := l.Weather.Current(ctx)
	if err != nil {
		l.Log.Warn("idle: weather fetch failed", "device", l.Device, "error", err)
		return ""
	}
	cond := l.Set.Choose(w.WMOCode, w.WindKPH)
	tod := animset.Night
	if w.IsDay {
		tod = animset.Day
	}
	key := cond + "-" + string(tod)
	if key == showing {
		return key
	}
	frames, delay, err := l.Set.Frames(cond, tod)
	if err != nil {
		l.Log.Error("idle: load animation", "device", l.Device, "variant", key, "error", err)
		return ""
	}
	if max := l.Framer.MaxFrames(); max > 0 && len(frames) > max {
		frames = frames[:max]
	}
	if err := l.Framer.SendFrames(ctx, frames, delay); err != nil {
		l.Log.Warn("idle: upload failed", "device", l.Device, "variant", key, "error", err)
		return ""
	}
	l.mu.Lock()
	// A write that landed during the upload wins.
	if l.lastOther.IsZero() || l.now().Sub(l.lastOther) >= l.Hold {
		l.showing = key
	}
	l.mu.Unlock()
	l.Log.Info("idle: showing weather loop", "device", l.Device, "variant", key,
		"wmo", w.WMOCode, "wind_kph", w.WindKPH)
	return key
}
