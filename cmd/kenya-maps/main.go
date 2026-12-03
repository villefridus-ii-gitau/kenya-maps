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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/api"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/engine"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		slog.Error("kenya-maps", "error", err.Error())
		os.Exit(1)
	}
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version" || args[0] == "-version") {
		_, err := fmt.Fprintln(stdout, version)
		return err
	}
	addr := strings.TrimSpace(getenv("KENYA_MAPS_LISTEN"))
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return errors.New("KENYA_MAPS_LISTEN must be a host and port")
	}
	if len(args) == 1 && (args[0] == "check" || args[0] == "health") {
		path := "/readyz"
		if args[0] == "health" {
			path = "/healthz"
		}
		return probeLocal(probeURL(host, port, path))
	}
	if len(args) != 0 {
		return errors.New("usage: kenya-maps [check|health|version]")
	}

	logger, err := newLogger(getenv("KENYA_MAPS_LOG_FORMAT"), stderr)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)

	tokens, err := loadTokens(getenv, logger)
	if err != nil {
		return err
	}
	timeout := 1500 * time.Millisecond
	if raw := strings.TrimSpace(getenv("KENYA_MAPS_ENGINE_TIMEOUT")); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil {
			return errors.New("invalid KENYA_MAPS_ENGINE_TIMEOUT")
		}
	}
	shutdownTimeout := 10 * time.Second
	if raw := strings.TrimSpace(getenv("KENYA_MAPS_SHUTDOWN_TIMEOUT")); raw != "" {
		shutdownTimeout, err = time.ParseDuration(raw)
		if err != nil || shutdownTimeout <= 0 || shutdownTimeout > 60*time.Second {
			return errors.New("KENYA_MAPS_SHUTDOWN_TIMEOUT must be positive and at most 60s")
		}
	}
	concurrency := 8
	if raw := strings.TrimSpace(getenv("KENYA_MAPS_CONCURRENCY")); raw != "" {
		concurrency, err = strconv.Atoi(raw)
		if err != nil {
			return errors.New("invalid KENYA_MAPS_CONCURRENCY")
		}
	}
	allowHTTP := false
	if raw := strings.TrimSpace(getenv("KENYA_MAPS_PRIVATE_HTTP")); raw != "" {
		allowHTTP, err = strconv.ParseBool(raw)
		if err != nil {
			return errors.New("invalid KENYA_MAPS_PRIVATE_HTTP")
		}
	}
	backend, err := engine.New(engine.Config{
		ValhallaURL:      strings.TrimSpace(getenv("KENYA_MAPS_VALHALLA_URL")),
		PhotonURL:        strings.TrimSpace(getenv("KENYA_MAPS_PHOTON_URL")),
		AllowPrivateHTTP: allowHTTP,
		Timeout:          timeout,
	})
	if err != nil {
		return err
	}
	handler, err := api.NewWithOptions(api.Options{
		Backend:     backend,
		Tokens:      tokens,
		Concurrency: concurrency,
		Logger:      logger,
	})
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		MaxHeaderBytes:    16 << 10,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      timeout + 5*time.Second,
		IdleTimeout:       30 * time.Second,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen for maps requests: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
	}()
	logger.Info("kenya-maps listening", "address", listener.Addr().String(), "version", version, "tokens", len(tokens))
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return err
		}
		return <-done
	}
}

func probeURL(host, port, path string) string {
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, port) + path
}

func probeLocal(target string) error {
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(target)
	if err != nil {
		return errors.New("kenya-maps probe failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusNoContent {
		return errors.New("kenya-maps is not ready")
	}
	return nil
}

func newLogger(format string, out io.Writer) (*slog.Logger, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "json":
		return slog.New(slog.NewJSONHandler(out, nil)), nil
	case "text":
		return slog.New(slog.NewTextHandler(out, nil)), nil
	default:
		return nil, errors.New("KENYA_MAPS_LOG_FORMAT must be json or text")
	}
}

func loadTokens(getenv func(string) string, logger *slog.Logger) ([]string, error) {
	primaryFile := strings.TrimSpace(getenv("KENYA_MAPS_TOKEN_FILE"))
	primary, err := maps.LoadToken(getenv("KENYA_MAPS_TOKEN"), primaryFile)
	if err != nil {
		return nil, err
	}
	warnTokenFilePerms(primaryFile, logger)
	tokens := []string{primary}

	prevTok := getenv("KENYA_MAPS_PREVIOUS_TOKEN")
	prevFile := strings.TrimSpace(getenv("KENYA_MAPS_PREVIOUS_TOKEN_FILE"))
	if prevTok != "" || prevFile != "" {
		previous, err := maps.LoadToken(prevTok, prevFile)
		if err != nil {
			return nil, fmt.Errorf("previous maps token: %w", err)
		}
		warnTokenFilePerms(prevFile, logger)
		tokens = append(tokens, previous)
	}
	return tokens, nil
}

func warnTokenFilePerms(path string, logger *slog.Logger) {
	if path == "" || logger == nil || runtime.GOOS == "windows" {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		logger.Warn("maps token file permissions are broader than 0600", "mode", fmt.Sprintf("%04o", info.Mode().Perm()))
	}
}
