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

const usageText = `usage: kenya-maps [command]

Commands:
  check     Probe /readyz on KENYA_MAPS_LISTEN (exit 0 when ready)
  health    Probe /healthz on KENYA_MAPS_LISTEN (exit 0 when healthy)
  version   Print the kenya-maps version
  help      Show this usage

With no command, kenya-maps serves the maps API using KENYA_MAPS_* environment variables.
`

var knownEnvVars = []string{
	"KENYA_MAPS_CONCURRENCY",
	"KENYA_MAPS_ENGINE_TIMEOUT",
	"KENYA_MAPS_LISTEN",
	"KENYA_MAPS_LOG_FORMAT",
	"KENYA_MAPS_PHOTON_URL",
	"KENYA_MAPS_PREVIOUS_TOKEN",
	"KENYA_MAPS_PREVIOUS_TOKEN_FILE",
	"KENYA_MAPS_PRIVATE_HTTP",
	"KENYA_MAPS_SHUTDOWN_TIMEOUT",
	"KENYA_MAPS_TOKEN",
	"KENYA_MAPS_TOKEN_FILE",
	"KENYA_MAPS_VALHALLA_URL",
}

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Environ(), os.Stdout, os.Stderr); err != nil {
		slog.Error("kenya-maps", "error", err.Error())
		os.Exit(1)
	}
}

func run(args []string, getenv func(string) string, environ []string, stdout, stderr io.Writer) error {
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-help" || args[0] == "-h") {
		_, err := fmt.Fprint(stdout, usageText)
		return err
	}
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
	if portNumber, perr := strconv.Atoi(port); perr != nil {
		// Named services (127.0.0.1:http) are legitimate; anything else is a typo.
		if _, lookupErr := net.LookupPort("tcp", port); lookupErr != nil {
			return fmt.Errorf("KENYA_MAPS_LISTEN port %q must be a number from 1 to 65535 or a known service name", port)
		}
	} else if portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("KENYA_MAPS_LISTEN port %q must be a number from 1 to 65535", port)
	}
	if len(args) == 1 && (args[0] == "check" || args[0] == "health") {
		path := "/readyz"
		if args[0] == "health" {
			path = "/healthz"
		}
		return probeLocal(probeURL(host, port, path))
	}
	if len(args) != 0 {
		switch args[0] {
		case "check", "health", "version", "help", "--help", "-help", "-h", "--version", "-version":
			return fmt.Errorf("command %q takes no arguments\n%s", args[0], strings.TrimSpace(usageText))
		}
		hint := ""
		if suggestion := suggestionFor(strings.TrimLeft(args[0], "-"), []string{"check", "health", "help", "version"}, 2); suggestion != "" {
			hint = fmt.Sprintf(" (did you mean %q?)", suggestion)
		}
		return fmt.Errorf("unknown command %q%s\n%s", args[0], hint, strings.TrimSpace(usageText))
	}

	logger, err := newLogger(getenv("KENYA_MAPS_LOG_FORMAT"), stderr)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)
	warnUnknownEnvVars(environ, logger)

	tokens, err := loadTokens(getenv, logger)
	if err != nil {
		return err
	}
	timeout := 1500 * time.Millisecond
	if raw := strings.TrimSpace(getenv("KENYA_MAPS_ENGINE_TIMEOUT")); raw != "" {
		timeout, err = time.ParseDuration(raw)
		if err != nil {
			if _, numErr := strconv.ParseFloat(raw, 64); numErr == nil {
				return fmt.Errorf("invalid KENYA_MAPS_ENGINE_TIMEOUT %q: include a unit such as ms or s", raw)
			}
			return fmt.Errorf("invalid KENYA_MAPS_ENGINE_TIMEOUT %q: use a duration such as 1500ms or 2s", raw)
		}
		if timeout <= 0 || timeout > 15*time.Second {
			return errors.New("KENYA_MAPS_ENGINE_TIMEOUT must be positive and at most 15s")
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
		if err != nil || concurrency < 1 || concurrency > 64 {
			return fmt.Errorf("invalid KENYA_MAPS_CONCURRENCY %q: must be an integer from 1 to 64", raw)
		}
	}
	allowHTTP := false
	if raw := strings.TrimSpace(getenv("KENYA_MAPS_PRIVATE_HTTP")); raw != "" {
		allowHTTP, err = parseBoolEnv(raw)
		if err != nil {
			return fmt.Errorf("invalid KENYA_MAPS_PRIVATE_HTTP %q: use true/false, yes/no, or on/off", raw)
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

// parseBoolEnv accepts the spellings operators actually put in env files
// (yes/no and on/off in addition to strconv.ParseBool's set).
func parseBoolEnv(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "t", "true", "yes", "y", "on":
		return true, nil
	case "0", "f", "false", "no", "n", "off":
		return false, nil
	default:
		return false, errors.New("not a boolean")
	}
}

// warnUnknownEnvVars flags misspelled KENYA_MAPS_* variables, which would
// otherwise be silently ignored while the operator believes they took effect.
// Only variable names (never values) are logged, with a closest-match hint.
func warnUnknownEnvVars(environ []string, logger *slog.Logger) {
	if logger == nil {
		return
	}
	known := make(map[string]struct{}, len(knownEnvVars))
	for _, name := range knownEnvVars {
		known[name] = struct{}{}
	}
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(name, "KENYA_MAPS_") {
			continue
		}
		if _, ok := known[name]; ok {
			continue
		}
		attrs := []any{"name", name}
		if suggestion := suggestionFor(name, knownEnvVars, 3); suggestion != "" {
			attrs = append(attrs, "suggestion", suggestion)
		}
		logger.Warn("ignoring unrecognized kenya-maps environment variable", attrs...)
	}
}

func suggestionFor(input string, candidates []string, maxDistance int) string {
	best := ""
	bestDistance := maxDistance + 1
	for _, candidate := range candidates {
		if distance := editDistance(input, candidate); distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	if bestDistance <= maxDistance {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	prev := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur := make([]int, len(br)+1)
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, min(cur[j-1]+1, prev[j-1]+cost))
		}
		prev = cur
	}
	return prev[len(br)]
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
