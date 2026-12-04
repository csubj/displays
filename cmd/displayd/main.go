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
	"github.com/csubj/displays/internal/config"
	"github.com/csubj/displays/internal/device"
	"github.com/csubj/displays/internal/httpapi"
	"github.com/csubj/displays/internal/idle"
	"github.com/csubj/displays/internal/registry"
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
			Set:      set,
			Weather:  weather.New(wi.Latitude, wi.Longitude),
			Interval: time.Duration(wi.IntervalMinutes) * time.Minute,
			Hold:     time.Duration(wi.HoldMinutes) * time.Minute,
			Log:      log,

			SpecialChance:   *wi.SpecialChance,
			SpecialDuration: time.Duration(wi.SpecialMinutes) * time.Minute,
		}
		api.OnWrite = idleLoop.NoteWrite
		api.Idle = map[string]httpapi.IdleController{wi.Device: idleLoop}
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
	log.Info("displayd starting", "listen", listen, "devices", names, "auth", cfg.APIToken != "")

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if idleLoop != nil {
		log.Info("weather idle loop enabled", "device", idleLoop.Device, "interval", idleLoop.Interval,
			"special_chance", idleLoop.SpecialChance)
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

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
