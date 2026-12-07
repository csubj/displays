// Command displayd is the HTTP control plane for the house pixel panels.
//
// It owns the LAN connection to each panel (a Divoom Pixoo-64 and an Ulanzi
// TC002 running Awtrix NG) and exposes a small JSON API that other services
// call to put text on them. Animations are supported for panels that accept
// uploaded frames.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/csubj/displays/assets"
	"github.com/csubj/displays/internal/animset"
	"github.com/csubj/displays/internal/busboard"
	"github.com/csubj/displays/internal/bussession"
	"github.com/csubj/displays/internal/config"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/hosted"
	"github.com/csubj/displays/internal/httpapi"
	"github.com/csubj/displays/internal/idle"
	"github.com/csubj/displays/internal/panel"
	"github.com/csubj/displays/internal/registry"
	"github.com/csubj/displays/internal/transit"
	"github.com/csubj/displays/internal/weather"
)

func main() {
	if err := run(); err != nil {
		slog.Error("displayd exited", "error", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", envOr("DISPLAYS_CONFIG", "/etc/displays/config.json"), "path to the device inventory")
	addr := flag.String("listen", "", "listen address (overrides config)")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	devices, err := registry.Build(cfg.Devices)
	if err != nil {
		return err
	}

	listen := cfg.Listen
	if *addr != "" {
		listen = *addr
	}

	api := httpapi.New(devices, cfg.APIToken, log)
	deliver := newDeliverers(cfg, devices, api)
	var idleLoop *idle.Loop
	if wi := cfg.WeatherIdle; wi != nil {
		framer, ok := devices[wi.Device].(device.Framer)
		if !ok {
			return fmt.Errorf("weather_idle: device %q does not accept frame uploads", wi.Device)
		}
		set, err := animset.Load(assets.Animations, assets.SeattleFerry)
		if err != nil {
			return err
		}
		idleLoop = &idle.Loop{
			Device:   wi.Device,
			Framer:   framer,
			Delivery: deliver(wi.Device, framer),
			Set:      set,
			Weather:  weather.New(wi.Latitude, wi.Longitude),
			Interval: time.Duration(wi.IntervalMinutes) * time.Minute,
			Hold:     time.Duration(wi.HoldMinutes) * time.Minute,
			Log:      log,

			SpecialChance:   *wi.SpecialChance,
			SpecialDuration: time.Duration(wi.SpecialMinutes) * time.Minute,
			Holidays:        *wi.Holidays,
		}
		api.OnWrite = idleLoop.NoteWrite
		api.Idle = map[string]httpapi.IdleController{wi.Device: idleLoop}
	}
	if err := wireBusBoards(cfg, devices, api, idleLoop, deliver, log); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              listen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		// A 64x64 animation upload of a few hundred frames can take a while on
		// a panel that answers one request at a time.
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	names := make([]string, 0, len(devices))
	for n, d := range devices {
		names = append(names, fmt.Sprintf("%s(%s)", n, d.Kind()))
	}
	log.Info("displayd starting", "listen", listen, "devices", names, "auth", cfg.APIToken != "",
		"public_base_url", cfg.PublicBaseURL)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if idleLoop != nil {
		log.Info("weather idle loop enabled", "device", idleLoop.Device, "interval", idleLoop.Interval,
			"special_chance", idleLoop.SpecialChance, "holidays", idleLoop.Holidays)
		go idleLoop.Run(ctx)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// wireBusBoards gives every panel that has a bus board (and the weather idle
// panel) a content arbiter, and a bus session manager for its presets.
func wireBusBoards(cfg *config.File, devices map[string]device.Device, api *httpapi.Server, idleLoop *idle.Loop,
	deliver func(string, device.Framer) *hosted.Deliverer, log *slog.Logger) error {
	api.Panels = map[string]*panel.Arbiter{}
	arbiter := func(name string) *panel.Arbiter {
		if a, ok := api.Panels[name]; ok {
			return a
		}
		a := &panel.Arbiter{Device: name, Clear: devices[name].Clear, Log: log}
		if idleLoop != nil && idleLoop.Device == name {
			a.Idle = idleLoop
		}
		api.Panels[name] = a
		return a
	}
	if idleLoop != nil {
		a := arbiter(idleLoop.Device)
		idleLoop.Gate = func(ctx context.Context, up func(context.Context) error) error {
			return a.Paint(ctx, panel.OwnerIdle, up)
		}
	}
	if len(cfg.BusBoards) == 0 {
		return nil
	}
	client := transit.New(cfg.Transit.BaseURL, cfg.TransitKey, time.Duration(cfg.Transit.TimeoutSeconds)*time.Second)
	api.Stops = client
	bg, err := busboard.LoadBackgrounds(assets.Animations, map[busboard.Livery]string{
		busboard.Metro: assets.BusBoard, busboard.RapidRide: assets.BusBoardRapidRide,
	})
	if err != nil {
		return err
	}
	api.Bus = map[string]httpapi.BusController{}
	managers := map[string]*bussession.Manager{}
	for _, b := range cfg.BusBoards {
		m, ok := managers[b.Device]
		if !ok {
			framer, isFramer := devices[b.Device].(device.Framer)
			if !isFramer {
				return fmt.Errorf("config: bus board %q: device %q does not accept frame uploads", b.Name, b.Device)
			}
			m = &bussession.Manager{Device: b.Device, Framer: framer, Arbiter: arbiter(b.Device),
				Transit: client, Backgrounds: bg, Boards: map[string]config.BusBoard{}, Log: log,
				Delivery: deliver(b.Device, framer)}
			if idleLoop != nil && idleLoop.Device == b.Device {
				m.Weather = idleLoop.Reading
			}
			managers[b.Device] = m
			api.Bus[b.Device] = m
		}
		m.Boards[b.Name] = b
	}
	for name, m := range managers {
		log.Info("bus boards enabled", "device", name, "boards", m.BoardNames())
	}
	return nil
}

// newDeliverers returns a constructor for the one Deliverer per panel that
// the idle loop and bus sessions share, so a hosted failure backs off the
// panel for both. With public_base_url set, the hosted store is served by the
// API and panels that can play a URL get hosted playback; otherwise every
// Deliverer only pushes.
func newDeliverers(cfg *config.File, devices map[string]device.Device, api *httpapi.Server) func(string, device.Framer) *hosted.Deliverer {
	var store *hosted.Store
	if cfg.PublicBaseURL != "" {
		store = &hosted.Store{}
		api.Hosted = store
	}
	made := map[string]*hosted.Deliverer{}
	return func(name string, framer device.Framer) *hosted.Deliverer {
		if d, ok := made[name]; ok {
			return d
		}
		d := &hosted.Deliverer{Device: name, Framer: framer, Store: store, BaseURL: cfg.PublicBaseURL}
		if p, ok := devices[name].(device.GIFPlayer); ok && store != nil {
			d.Player = p
		}
		made[name] = d
		return d
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
