// Package animset loads a condition-keyed animation set (for example the
// weather-aware seattle-ferry loops) from its manifest.json, and turns a
// weather reading into the GIF, or the panel frames, to show.
//
// A set directory looks like:
//
//	manifest.json
//	<condition>-day.gif
//	<condition>-night.gif
//
// The manifest is written by tools/pixelframes/weather_set.py; file names are
// read from it, never derived here, so the generator owns the layout.
package animset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"io/fs"
	"path"
	"sort"
	"time"

	"github.com/csubj/displays/internal/device"
)

// TimeOfDay selects the day or night variant of a condition.
type TimeOfDay string

const (
	Day   TimeOfDay = "day"
	Night TimeOfDay = "night"
)

// Manifest mirrors manifest.json.
type Manifest struct {
	Set              string      `json:"set"`
	Description      string      `json:"description"`
	Width            int         `json:"width"`
	Height           int         `json:"height"`
	Frames           int         `json:"frames"`
	FrameDelayMS     int         `json:"frame_delay_ms"`
	DefaultCondition string      `json:"default_condition"`
	WindyKPH         float64     `json:"windy_kph"`
	WindyOverrides   []string    `json:"windy_overrides"`
	Conditions       []Condition `json:"conditions"`
}

// Condition is one weather type and its per-time-of-day files.
type Condition struct {
	Name     string               `json:"name"`
	Label    string               `json:"label"`
	WMOCodes []int                `json:"wmo_codes"`
	Variants map[TimeOfDay]string `json:"variants"`
	// Manual conditions (meteors, ufo-attack, ...) are never chosen from a
	// forecast; they are shown only when explicitly triggered.
	Manual bool `json:"manual"`
	// Dates makes a condition a holiday: on a matching local day it replaces
	// the forecast for the whole day and night. See dateRule for the syntax.
	// Holidays, like manual conditions, have no WMO codes.
	Dates []string `json:"dates,omitempty"`
}

// Holiday reports whether the condition is a dated holiday.
func (c Condition) Holiday() bool { return len(c.Dates) > 0 }

// forecast reports whether a forecast reading may land on the condition.
func (c Condition) forecast() bool { return !c.Manual && !c.Holiday() }

// ErrUnknownCondition is returned for a condition the set has no variant for.
var ErrUnknownCondition = errors.New("unknown condition")

// Set is a loaded, validated animation set.
type Set struct {
	fsys     fs.FS
	dir      string
	manifest Manifest
	byName   map[string]Condition
	byWMO    map[int]string
	windy    map[string]bool
	dates    map[string][]dateRule
}

// Load reads dir/manifest.json from fsys and checks that every variant it
// names exists, that condition names and WMO codes are unique, and that the
// default and windy conditions are real.
func Load(fsys fs.FS, dir string) (*Set, error) {
	raw, err := fs.ReadFile(fsys, path.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("animset: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("animset: %s/manifest.json: %w", dir, err)
	}
	s := &Set{fsys: fsys, dir: dir, manifest: m,
		byName: map[string]Condition{}, byWMO: map[int]string{}, windy: map[string]bool{},
		dates: map[string][]dateRule{}}
	for _, c := range m.Conditions {
		if c.Name == "" {
			return nil, fmt.Errorf("animset: %s: condition with no name", dir)
		}
		if _, dup := s.byName[c.Name]; dup {
			return nil, fmt.Errorf("animset: %s: duplicate condition %q", dir, c.Name)
		}
		for _, tod := range []TimeOfDay{Day, Night} {
			file, ok := c.Variants[tod]
			if !ok {
				return nil, fmt.Errorf("animset: %s: condition %q has no %s variant", dir, c.Name, tod)
			}
			if _, err := fs.Stat(fsys, path.Join(dir, file)); err != nil {
				return nil, fmt.Errorf("animset: %s: condition %q: %w", dir, c.Name, err)
			}
		}
		if c.Manual && len(c.WMOCodes) > 0 {
			return nil, fmt.Errorf("animset: %s: manual condition %q must not list WMO codes", dir, c.Name)
		}
		if c.Holiday() {
			if c.Manual || len(c.WMOCodes) > 0 {
				return nil, fmt.Errorf("animset: %s: holiday %q must be neither manual nor list WMO codes", dir, c.Name)
			}
			for _, d := range c.Dates {
				r, err := parseDateRule(d)
				if err != nil {
					return nil, fmt.Errorf("animset: %s: holiday %q: %w", dir, c.Name, err)
				}
				s.dates[c.Name] = append(s.dates[c.Name], r)
			}
		}
		for _, code := range c.WMOCodes {
			if prev, dup := s.byWMO[code]; dup {
				return nil, fmt.Errorf("animset: %s: WMO code %d maps to both %q and %q", dir, code, prev, c.Name)
			}
			s.byWMO[code] = c.Name
		}
		s.byName[c.Name] = c
	}
	if c, ok := s.byName[m.DefaultCondition]; !ok || !c.forecast() {
		return nil, fmt.Errorf("animset: %s: default condition %q is not a forecast condition in the set", dir, m.DefaultCondition)
	}
	for _, name := range m.WindyOverrides {
		if c, ok := s.byName[name]; !ok || !c.forecast() {
			return nil, fmt.Errorf("animset: %s: windy override %q is not a forecast condition in the set", dir, name)
		}
		s.windy[name] = true
	}
	if len(s.windy) > 0 {
		if c, ok := s.byName["windy"]; !ok || !c.forecast() {
			return nil, fmt.Errorf("animset: %s: windy_overrides set but no \"windy\" condition", dir)
		}
	}
	return s, nil
}

// Manifest returns the parsed manifest.
func (s *Set) Manifest() Manifest { return s.manifest }

// Conditions lists the condition names in manifest order.
func (s *Set) Conditions() []string {
	out := make([]string, 0, len(s.manifest.Conditions))
	for _, c := range s.manifest.Conditions {
		out = append(out, c.Name)
	}
	return out
}

// WMOCodes lists every WMO weather code the set maps, ascending.
func (s *Set) WMOCodes() []int {
	out := make([]int, 0, len(s.byWMO))
	for code := range s.byWMO {
		out = append(out, code)
	}
	sort.Ints(out)
	return out
}

// Manual lists the conditions that are only shown when explicitly
// triggered, in manifest order.
func (s *Set) Manual() []string {
	var out []string
	for _, c := range s.manifest.Conditions {
		if c.Manual {
			out = append(out, c.Name)
		}
	}
	return out
}

// IsManual reports whether a condition exists and is trigger-only.
func (s *Set) IsManual(condition string) bool {
	c, ok := s.byName[condition]
	return ok && c.Manual
}

// Holidays lists the dated holiday conditions, in manifest order.
func (s *Set) Holidays() []string {
	var out []string
	for _, c := range s.manifest.Conditions {
		if c.Holiday() {
			out = append(out, c.Name)
		}
	}
	return out
}

// HolidayOn returns the holiday whose dates match the calendar day of t (in
// t's location). When two match, the first in manifest order wins.
func (s *Set) HolidayOn(t time.Time) (string, bool) {
	y, m, d := t.Date()
	for _, c := range s.manifest.Conditions {
		for _, r := range s.dates[c.Name] {
			if r.matches(y, m, d) {
				return c.Name, true
			}
		}
	}
	return "", false
}

// Has reports whether the set has a condition of that name.
func (s *Set) Has(condition string) bool {
	_, ok := s.byName[condition]
	return ok
}

// ConditionForWMO maps a WMO weather-interpretation code (Open-Meteo's
// weather_code) to a condition. Unknown codes map to the default condition and
// report ok=false.
func (s *Set) ConditionForWMO(code int) (name string, ok bool) {
	if name, ok := s.byWMO[code]; ok {
		return name, true
	}
	return s.manifest.DefaultCondition, false
}

// Choose picks the condition for a forecast reading: the WMO code's condition,
// replaced by "windy" when the wind is at or above the manifest threshold and
// the base condition is one windy may override (it never hides rain or fog).
func (s *Set) Choose(wmoCode int, windKPH float64) string {
	name, _ := s.ConditionForWMO(wmoCode)
	if s.manifest.WindyKPH > 0 && windKPH >= s.manifest.WindyKPH && s.windy[name] {
		return "windy"
	}
	return name
}

// File returns the set-relative path of a variant, e.g.
// "animations/seattle-ferry/rain-night.gif".
func (s *Set) File(condition string, tod TimeOfDay) (string, error) {
	c, ok := s.byName[condition]
	if !ok {
		return "", fmt.Errorf("animset: %w %q (have %v)", ErrUnknownCondition, condition, s.Conditions())
	}
	file, ok := c.Variants[tod]
	if !ok {
		return "", fmt.Errorf("animset: time of day must be %q or %q, not %q", Day, Night, tod)
	}
	return path.Join(s.dir, file), nil
}

// GIF returns the raw GIF bytes of a variant, ready to host for
// POST /v1/devices/{name}/gif.
func (s *Set) GIF(condition string, tod TimeOfDay) ([]byte, error) {
	p, err := s.File(condition, tod)
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(s.fsys, p)
}

// Frames decodes a variant into panel frames and the per-frame delay, ready
// for device.Framer.SendFrames.
func (s *Set) Frames(condition string, tod TimeOfDay) ([]device.Frame, int, error) {
	raw, err := s.GIF(condition, tod)
	if err != nil {
		return nil, 0, err
	}
	return DecodeGIF(raw)
}

// DecodeGIF composites every frame of a GIF onto a full canvas and returns
// raw RGB24 frames plus the delay of the first frame in milliseconds.
func DecodeGIF(raw []byte) ([]device.Frame, int, error) {
	g, err := gif.DecodeAll(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, fmt.Errorf("animset: decode gif: %w", err)
	}
	if len(g.Image) == 0 {
		return nil, 0, errors.New("animset: gif has no frames")
	}
	w, h := g.Config.Width, g.Config.Height
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	frames := make([]device.Frame, 0, len(g.Image))
	for i, img := range g.Image {
		var restore *image.RGBA
		if i < len(g.Disposal) && g.Disposal[i] == gif.DisposalPrevious {
			restore = image.NewRGBA(canvas.Bounds())
			copy(restore.Pix, canvas.Pix)
		}
		draw.Draw(canvas, img.Bounds(), img, img.Bounds().Min, draw.Over)
		px := make([]byte, 0, w*h*3)
		for p := 0; p < len(canvas.Pix); p += 4 {
			px = append(px, canvas.Pix[p], canvas.Pix[p+1], canvas.Pix[p+2])
		}
		frames = append(frames, device.Frame{Width: w, Height: h, Pixels: px})
		if i < len(g.Disposal) {
			switch g.Disposal[i] {
			case gif.DisposalBackground:
				draw.Draw(canvas, img.Bounds(), image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				canvas = restore
			}
		}
	}
	delay := 100
	if len(g.Delay) > 0 && g.Delay[0] > 0 {
		delay = g.Delay[0] * 10
	}
	return frames, delay, nil
}
