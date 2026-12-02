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
}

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
	return &f, nil
}
