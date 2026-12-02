// Command displayd is the HTTP control plane for the house pixel panels.
//
// It owns the LAN connection to each panel (a Divoom Pixoo-64 and an Ulanzi
// TC002 running Awtrix 3) and exposes a small JSON API that other services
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

	"github.com/csubj/displays/internal/config"
	"github.com/csubj/displays/internal/httpapi"
	"github.com/csubj/displays/internal/registry"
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

	srv := &http.Server{
		Addr:              listen,
		Handler:           httpapi.New(devices, cfg.APIToken, log).Handler(),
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
