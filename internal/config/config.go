// Package config loads the service's device inventory.
//
// The inventory is a plain JSON file (no YAML dependency) mounted into the pod
// from a ConfigMap. Panels are addressed by LAN IP; give each one a DHCP
// reservation on the UDM Pro so the address never moves.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/csubj/displays/internal/device"
)

// File is the on-disk shape of config.json.
type File struct {
	// Devices is the inventory this instance manages.
	Devices []device.Config `json:"devices"`
	// APIToken, when set, is required as "Authorization: Bearer <token>" on
	// every /v1 route. The cluster ingress is LAN-only, but the service also
	// writes to physical hardware, so a token keeps stray curls honest.
	APIToken string `json:"api_token"`
	// Listen is the HTTP listen address. Default ":8080".
	Listen string `json:"listen"`
	// WeatherIdle, when set, keeps a weather-matched ferry loop on one panel
	// while nothing else is using it.
	WeatherIdle *WeatherIdle `json:"weather_idle"`
	// Transit configures the OneBusAway client used by bus boards.
	Transit *Transit `json:"transit"`
	// BusBoards are named presets a client can show with
	// POST /v1/devices/{name}/bus.
	BusBoards []BusBoard `json:"bus_boards"`
	// PublicBaseURL is the plain-http address at which the panels reach
	// displayd, e.g. "http://displays.hcf". When set, animations are hosted
	// at <base>/hosted/... and played by URL, with frame push as the
	// fallback. Empty keeps push-only delivery.
	PublicBaseURL string `json:"public_base_url"`

	// TransitKey is the OneBusAway API key from DISPLAYS_TRANSIT_KEY. It is
	// never read from the file and never serialised.
	TransitKey string `json:"-"`
}

// TransitKeyEnv names the environment variable that carries the OneBusAway
// API key.
const TransitKeyEnv = "DISPLAYS_TRANSIT_KEY"

// Transit configures the OneBusAway client.
type Transit struct {
	// BaseURL defaults to the Puget Sound deployment.
	BaseURL string `json:"base_url"`
	// TimeoutSeconds bounds each request. Default 10.
	TimeoutSeconds int `json:"timeout_seconds"`
}

// BusBoard is one named bus board preset.
type BusBoard struct {
	Name string `json:"name"`
	// Device must be a frame-capable panel (checked when the service wires
	// the drivers, because only the driver knows).
	Device string `json:"device"`
	// PollSeconds between upstream requests per stop. Default 30, range
	// [20, 300].
	PollSeconds int `json:"poll_seconds"`
	// LookaheadMinutes of arrivals to request. Default 60, range [5, 180].
	LookaheadMinutes int       `json:"lookahead_minutes"`
	Stops            []BusStop `json:"stops"`
}

// BusStop is one OneBusAway stop on a board.
type BusStop struct {
	// ID is the OneBusAway stop id, e.g. "1_22630".
	ID    string `json:"id"`
	Label string `json:"label"`
	// Routes are route short names to show; empty shows every route.
	Routes []string `json:"routes"`
}

// Bus board limits.
const (
	MinPollSeconds      = 20
	MaxPollSeconds      = 300
	MinLookaheadMinutes = 5
	MaxLookaheadMinutes = 180
)

// WeatherIdle configures the weather idle loop (see internal/idle).
type WeatherIdle struct {
	// Device names the panel; it must support frame uploads (pixoo).
	Device    string  `json:"device"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	// IntervalMinutes between weather checks. Default 15.
	IntervalMinutes int `json:"interval_minutes"`
	// HoldMinutes the loop stays off the panel after another write. Default 5.
	HoldMinutes int `json:"hold_minutes"`
	// SpecialChance is the probability (0..1) that a scheduled check shows a
	// random special (meteors, ufo-attack, ...) instead of the weather.
	// Omitted means DefaultSpecialChance; 0 turns it off.
	SpecialChance *float64 `json:"special_chance"`
	// SpecialMinutes a random special stays up. Default 30.
	SpecialMinutes int `json:"special_minutes"`
	// Holidays shows the set's dated holiday loops (christmas, halloween, ...)
	// for the whole local day instead of the weather. Omitted means true.
	Holidays *bool `json:"holidays"`
}

// DefaultSpecialChance is the random-special probability per check when the
// config omits it: about once every 2-3 days at a 15-minute interval.
const DefaultSpecialChance = 0.005

// Load reads and validates a config file. DISPLAYS_API_TOKEN overrides the
// token from the file, so the value can come from a Secret instead.
func Load(path string) (*File, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	var f File
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	if v := os.Getenv("DISPLAYS_API_TOKEN"); v != "" {
		f.APIToken = v
	}
	if f.Listen == "" {
		f.Listen = ":8080"
	}
	if len(f.Devices) == 0 {
		return nil, errors.New("config: no devices defined")
	}

	seen := make(map[string]bool, len(f.Devices))
	for i, d := range f.Devices {
		n, err := d.Normalize()
		if err != nil {
			return nil, err
		}
		if seen[n.Name] {
			return nil, fmt.Errorf("config: duplicate device name %q", n.Name)
		}
		seen[n.Name] = true
		f.Devices[i] = n
	}
	if wi := f.WeatherIdle; wi != nil {
		if !seen[wi.Device] {
			return nil, fmt.Errorf("config: weather_idle.device %q is not a configured device", wi.Device)
		}
		if wi.Latitude == 0 && wi.Longitude == 0 {
			return nil, errors.New("config: weather_idle needs latitude and longitude")
		}
		if wi.IntervalMinutes <= 0 {
			wi.IntervalMinutes = 15
		}
		if wi.HoldMinutes <= 0 {
			wi.HoldMinutes = 5
		}
		if wi.SpecialChance == nil {
			c := DefaultSpecialChance
			wi.SpecialChance = &c
		}
		if *wi.SpecialChance < 0 || *wi.SpecialChance > 1 {
			return nil, fmt.Errorf("config: weather_idle.special_chance %v must be between 0 and 1", *wi.SpecialChance)
		}
		if wi.SpecialMinutes <= 0 {
			wi.SpecialMinutes = 30
		}
		if wi.Holidays == nil {
			on := true
			wi.Holidays = &on
		}
	}
	if err := f.validateBusBoards(seen); err != nil {
		return nil, err
	}
	base, err := normalizePublicBaseURL(f.PublicBaseURL)
	if err != nil {
		return nil, err
	}
	f.PublicBaseURL = base
	return &f, nil
}

// normalizePublicBaseURL checks public_base_url: plain http (the Pixoo
// firmware cannot download over TLS), a host, no query or fragment. A
// trailing slash is dropped so paths can be appended. Empty stays empty.
func normalizePublicBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("config: public_base_url %q: %w", raw, err)
	}
	if u.Scheme != "http" {
		return "", fmt.Errorf("config: public_base_url %q must use http (panels cannot download over https)", raw)
	}
	if u.Host == "" {
		return "", fmt.Errorf("config: public_base_url %q has no host", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", fmt.Errorf("config: public_base_url %q must not have a query or fragment", raw)
	}
	return strings.TrimRight(raw, "/"), nil
}

// validateBusBoards fills bus board defaults and rejects invalid presets.
// Every error names the board and the field.
func (f *File) validateBusBoards(devices map[string]bool) error {
	if f.Transit == nil {
		f.Transit = &Transit{}
	}
	if f.Transit.TimeoutSeconds <= 0 {
		f.Transit.TimeoutSeconds = 10
	}
	if len(f.BusBoards) == 0 {
		return nil
	}
	f.TransitKey = strings.TrimSpace(os.Getenv(TransitKeyEnv))
	if f.TransitKey == "" {
		return fmt.Errorf("config: bus_boards are configured but %s is not set", TransitKeyEnv)
	}
	names := map[string]bool{}
	for i := range f.BusBoards {
		b := &f.BusBoards[i]
		b.Name = strings.TrimSpace(b.Name)
		if b.Name == "" {
			return fmt.Errorf("config: bus_boards[%d].name is required", i)
		}
		if names[b.Name] {
			return fmt.Errorf("config: duplicate bus board name %q", b.Name)
		}
		names[b.Name] = true
		if !devices[b.Device] {
			return fmt.Errorf("config: bus board %q: device %q is not a configured device", b.Name, b.Device)
		}
		if b.PollSeconds == 0 {
			b.PollSeconds = 30
		}
		if b.PollSeconds < MinPollSeconds || b.PollSeconds > MaxPollSeconds {
			return fmt.Errorf("config: bus board %q: poll_seconds %d must be between %d and %d",
				b.Name, b.PollSeconds, MinPollSeconds, MaxPollSeconds)
		}
		if b.LookaheadMinutes == 0 {
			b.LookaheadMinutes = 60
		}
		if b.LookaheadMinutes < MinLookaheadMinutes || b.LookaheadMinutes > MaxLookaheadMinutes {
			return fmt.Errorf("config: bus board %q: lookahead_minutes %d must be between %d and %d",
				b.Name, b.LookaheadMinutes, MinLookaheadMinutes, MaxLookaheadMinutes)
		}
		if len(b.Stops) == 0 {
			return fmt.Errorf("config: bus board %q: stops must not be empty", b.Name)
		}
		for j := range b.Stops {
			s := &b.Stops[j]
			s.ID, s.Label = strings.TrimSpace(s.ID), strings.TrimSpace(s.Label)
			if s.ID == "" {
				return fmt.Errorf("config: bus board %q: stops[%d].id is required", b.Name, j)
			}
			if s.Label == "" {
				return fmt.Errorf("config: bus board %q: stops[%d].label is required", b.Name, j)
			}
			for k, r := range s.Routes {
				if strings.TrimSpace(r) == "" {
					return fmt.Errorf("config: bus board %q: stops[%d].routes[%d] is empty", b.Name, j, k)
				}
			}
		}
	}
	return nil
}

// BusBoard returns the named preset.
func (f *File) BusBoard(name string) (BusBoard, bool) {
	for _, b := range f.BusBoards {
		if b.Name == name {
			return b, true
		}
	}
	return BusBoard{}, false
}
