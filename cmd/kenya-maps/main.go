package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mwangigitau/kenya-maps/internal/api"
	"github.com/mwangigitau/kenya-maps/internal/engine"
)

func main() {
	if err := run(); err != nil {
		slog.Error("kenya-maps", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	addr := os.Getenv("KENYA_MAPS_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return errors.New("KENYA_MAPS_LISTEN must be a host and port")
	}
	if len(os.Args) == 2 && os.Args[1] == "check" {
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Get("http://127.0.0.1:" + port + "/readyz")
		if err != nil {
			return errors.New("kenya-maps readiness check failed")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			return errors.New("kenya-maps is not ready")
		}
		return nil
	}
	if len(os.Args) != 1 {
		return errors.New("usage: kenya-maps [check]")
	}
	token, err := readToken()
	if err != nil {
		return err
	}
	timeout := 1500 * time.Millisecond
	if raw := os.Getenv("KENYA_MAPS_ENGINE_TIMEOUT"); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil {
			return errors.New("invalid KENYA_MAPS_ENGINE_TIMEOUT")
		}
	}
	concurrency := 8
	if raw := os.Getenv("KENYA_MAPS_CONCURRENCY"); raw != "" {
		concurrency, err = strconv.Atoi(raw)
		if err != nil {
			return errors.New("invalid KENYA_MAPS_CONCURRENCY")
		}
	}
	allowHTTP := false
	if raw := os.Getenv("KENYA_MAPS_PRIVATE_HTTP"); raw != "" {
		allowHTTP, err = strconv.ParseBool(raw)
		if err != nil {
			return errors.New("invalid KENYA_MAPS_PRIVATE_HTTP")
		}
	}
	backend, err := engine.New(engine.Config{
		ValhallaURL: os.Getenv("KENYA_MAPS_VALHALLA_URL"), PhotonURL: os.Getenv("KENYA_MAPS_PHOTON_URL"),
		AllowPrivateHTTP: allowHTTP, Timeout: timeout,
	})
	if err != nil {
		return err
	}
	handler, err := api.New(backend, token, concurrency)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr: addr, Handler: handler, MaxHeaderBytes: 16 << 10,
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: timeout + 5*time.Second, IdleTimeout: 30 * time.Second,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen for maps requests: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	slog.Info("kenya-maps listening", "address", listener.Addr().String())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func readToken() (string, error) {
	file := os.Getenv("KENYA_MAPS_TOKEN_FILE")
	token := os.Getenv("KENYA_MAPS_TOKEN")
	if file == "" {
		return token, nil
	}
	if token != "" {
		return "", errors.New("configure one maps token source")
	}
	input, err := os.Open(file)
	if err != nil {
		return "", errors.New("cannot open maps token file")
	}
	defer input.Close()
	raw, err := io.ReadAll(io.LimitReader(input, 259))
	if err != nil || len(raw) > 258 {
		return "", errors.New("cannot read maps token file")
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}
