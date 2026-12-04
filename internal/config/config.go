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
}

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
	}
	return &f, nil
}
