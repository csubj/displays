// Package registry maps configured panels onto their drivers.
package registry

import (
	"fmt"

	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/device/awtrix"
	"github.com/csubj/displays/internal/device/pixoo"
)

// Build creates one driver per configured device, keyed by name.
func Build(cfgs []device.Config) (map[string]device.Device, error) {
	out := make(map[string]device.Device, len(cfgs))
	for _, cfg := range cfgs {
		var (
			d   device.Device
			err error
		)
		switch cfg.Kind {
		case device.KindPixoo:
			d, err = pixoo.New(cfg)
		case device.KindAwtrix:
			d, err = awtrix.New(cfg)
		default:
			err = fmt.Errorf("registry: unknown device kind %q", cfg.Kind)
		}
		if err != nil {
			return nil, err
		}
		if _, dup := out[cfg.Name]; dup {
			return nil, fmt.Errorf("registry: duplicate device %q", cfg.Name)
		}
		out[cfg.Name] = d
	}
	return out, nil
}
