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
	if err := run([]string{"version"}, func(string) string { return "" }, &stdout, &stderr); err != nil {
		t.Fatalf("version failed: %v", err)
	}
	if strings.TrimSpace(stdout.String()) == "" {
		t.Fatal("expected non-empty version output")
	}

	if err := run([]string{"unknown", "extra"}, func(string) string { return "" }, &stdout, &stderr); err == nil {
		t.Fatal("expected usage error for unknown args")
	}
	if err := run(nil, func(k string) string {
		if k == "KENYA_MAPS_LISTEN" {
			return "bad-listen-no-port"
		}
		return ""
	}, &stdout, &stderr); err == nil {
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
	if err := run([]string{"health"}, env, &stdout, &stderr); err != nil {
		t.Fatalf("health probe failed: %v", err)
	}
	if err := run([]string{"check"}, env, &stdout, &stderr); err != nil {
		t.Fatalf("check probe failed: %v", err)
	}
	ready = false
	if err := run([]string{"check"}, env, &stdout, &stderr); err == nil {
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
