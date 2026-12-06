package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProbeURL(t *testing.T) {
	cases := []struct {
		host, port, path, want string
	}{
		{"", "8080", "/readyz", "http://127.0.0.1:8080/readyz"},
		{"0.0.0.0", "8080", "/readyz", "http://127.0.0.1:8080/readyz"},
		{"::", "8080", "/healthz", "http://[::1]:8080/healthz"},
		{"127.0.0.1", "8086", "/readyz", "http://127.0.0.1:8086/readyz"},
		{"::1", "8086", "/readyz", "http://[::1]:8086/readyz"},
	}
	for _, tc := range cases {
		if got := probeURL(tc.host, tc.port, tc.path); got != tc.want {
			t.Fatalf("probeURL(%q,%q,%q) = %q, want %q", tc.host, tc.port, tc.path, got, tc.want)
		}
	}
}

func TestRunSubcommandsAndConfigErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"version"}, func(string) string { return "" }, nil, &stdout, &stderr); err != nil {
		t.Fatalf("version failed: %v", err)
	}
	if strings.TrimSpace(stdout.String()) == "" {
		t.Fatal("expected non-empty version output")
	}

	if err := run([]string{"unknown", "extra"}, func(string) string { return "" }, nil, &stdout, &stderr); err == nil {
		t.Fatal("expected usage error for unknown args")
	}
	if err := run(nil, func(k string) string {
		if k == "KENYA_MAPS_LISTEN" {
			return "bad-listen-no-port"
		}
		return ""
	}, nil, &stdout, &stderr); err == nil {
		t.Fatal("expected error for invalid listen address")
	}

	// Probe check and health subcommands against an httptest server.
	ready := true
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusNoContent)
		case "/readyz":
			if ready {
				w.WriteHeader(http.StatusNoContent)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}
	}))
	defer ts.Close()
	listenAddr := ts.Listener.Addr().(*net.TCPAddr).String()
	env := func(k string) string {
		if k == "KENYA_MAPS_LISTEN" {
			return listenAddr
		}
		return ""
	}
	if err := run([]string{"health"}, env, nil, &stdout, &stderr); err != nil {
		t.Fatalf("health probe failed: %v", err)
	}
	if err := run([]string{"check"}, env, nil, &stdout, &stderr); err != nil {
		t.Fatalf("check probe failed: %v", err)
	}
	ready = false
	if err := run([]string{"check"}, env, nil, &stdout, &stderr); err == nil {
		t.Fatal("expected check probe failure when not ready")
	}
}

func TestLoadTokensAndLogger(t *testing.T) {
	const (
		tok1 = "primary-token-0123456789abcdefghijklmnopqrstuvwxyz"
		tok2 = "previous-token-9876543210zyxwvutsrqponmlkjihgfedcb"
	)
	dir := t.TempDir()
	f1 := filepath.Join(dir, "t1")
	f2 := filepath.Join(dir, "t2")
	if err := os.WriteFile(f1, []byte(tok1+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte(tok2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	logger, err := newLogger("json", &logBuf)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := loadTokens(func(k string) string {
		switch k {
		case "KENYA_MAPS_TOKEN_FILE":
			return f1
		case "KENYA_MAPS_PREVIOUS_TOKEN_FILE":
			return f2
		default:
			return ""
		}
	}, logger)
	if err != nil {
		t.Fatalf("loadTokens failed: %v", err)
	}
	if len(tokens) != 2 || tokens[0] != tok1 || tokens[1] != tok2 {
		t.Fatalf("unexpected tokens: %v", tokens)
	}
	if !strings.Contains(logBuf.String(), "permissions") {
		t.Fatalf("expected broad permission warning for 0644 file, got: %s", logBuf.String())
	}
	if strings.Contains(logBuf.String(), tok1) || strings.Contains(logBuf.String(), tok2) {
		t.Fatalf("logs leaked token: %s", logBuf.String())
	}

	if _, err := newLogger("text", &logBuf); err != nil {
		t.Fatalf("text logger failed: %v", err)
	}
	if _, err := newLogger("yaml", &logBuf); err == nil {
		t.Fatal("expected error for invalid log format")
	}
}

func TestRunHelpAndSuggestedCommands(t *testing.T) {
	for _, arg := range []string{"help", "--help", "-h"} {
		var stdout, stderr bytes.Buffer
		if err := run([]string{arg}, func(string) string { return "" }, nil, &stdout, &stderr); err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		if !strings.Contains(stdout.String(), "check") || !strings.Contains(stdout.String(), "version") {
			t.Fatalf("%s: expected usage text, got %q", arg, stdout.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"check", "extra"}, func(string) string { return "" }, nil, &stdout, &stderr); err == nil ||
		!strings.Contains(err.Error(), "takes no arguments") {
		t.Fatalf("check with extra arg: got %v, want takes-no-arguments error", err)
	}
	if err := run([]string{"version", "extra"}, func(string) string { return "" }, nil, &stdout, &stderr); err == nil ||
		!strings.Contains(err.Error(), "takes no arguments") {
		t.Fatalf("version with extra arg: got %v, want takes-no-arguments error", err)
	}
	for typo, want := range map[string]string{"chek": "check", "verson": "version", "hlth": "health", "--hepl": "help"} {
		var stdout, stderr bytes.Buffer
		err := run([]string{typo}, func(string) string { return "" }, nil, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "did you mean") || !strings.Contains(err.Error(), want) {
			t.Fatalf("typo %q: expected suggestion %q, got %v", typo, want, err)
		}
	}
}

func TestRunWarnsOnMisspelledEnvVars(t *testing.T) {
	var stdout, stderr bytes.Buffer
	environ := []string{
		"KENYA_MAPS_CONCURANCY=4",
		"KENYA_MAPS_VALHALLLA_URL=http://127.0.0.1:8002",
		"UNRELATED_SETTING=1",
		"KENYA_MAPS_LISTEN=127.0.0.1:0",
	}
	// No token configured, so the run fails after the warnings are emitted.
	err := run(nil, func(string) string { return "" }, environ, &stdout, &stderr)
	if err == nil {
		t.Fatal("expected token configuration error")
	}
	logs := stderr.String()
	for _, want := range []string{"KENYA_MAPS_CONCURANCY", "KENYA_MAPS_CONCURRENCY", "KENYA_MAPS_VALHALLLA_URL", "KENYA_MAPS_VALHALLA_URL"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected warning mentioning %s, got:\n%s", want, logs)
		}
	}
	if !strings.Contains(logs, "KENYA_MAPS_LISTEN") && strings.Contains(logs, `"name":"KENYA_MAPS_LISTEN"`) {
		t.Fatal("known env vars must not be warned about")
	}
}

func TestRunConfigValueHints(t *testing.T) {
	cases := []struct {
		env, value, want string
	}{
		{"KENYA_MAPS_ENGINE_TIMEOUT", "1500", "include a unit"},
		{"KENYA_MAPS_ENGINE_TIMEOUT", "99s", "at most 15s"},
		{"KENYA_MAPS_CONCURRENCY", "0", "1 to 64"},
		{"KENYA_MAPS_CONCURRENCY", "eight", "1 to 64"},
		{"KENYA_MAPS_PRIVATE_HTTP", "maybe", "yes/no"},
		{"KENYA_MAPS_LISTEN", "127.0.0.1:99999", "1 to 65535"},
		{"KENYA_MAPS_LISTEN", "127.0.0.1:nosuchservice", "1 to 65535"},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		err := run(nil, func(k string) string {
			if k == tc.env {
				return tc.value
			}
			if k == "KENYA_MAPS_TOKEN" {
				return "config-hint-test-token-0123456789abcdefghijklm"
			}
			return ""
		}, nil, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s=%q: got %v, want hint %q", tc.env, tc.value, err, tc.want)
		}
	}
	// yes/on spellings are accepted for the boolean env var (failure then
	// comes later, at token loading, which proves parsing got past it).
	for _, value := range []string{"yes", "on", "TRUE"} {
		var stdout, stderr bytes.Buffer
		err := run(nil, func(k string) string {
			if k == "KENYA_MAPS_PRIVATE_HTTP" {
				return value
			}
			return ""
		}, nil, &stdout, &stderr)
		if err == nil || strings.Contains(err.Error(), "KENYA_MAPS_PRIVATE_HTTP") {
			t.Fatalf("KENYA_MAPS_PRIVATE_HTTP=%q should parse, then fail on token; got %v", value, err)
		}
	}
}
