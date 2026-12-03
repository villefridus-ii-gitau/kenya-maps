package maps_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

const testToken = "test-only-token-0123456789abcdefghijklmnopqrstuvwxyz"

func TestClientRejectsRedirectsAndOversizedResponses(t *testing.T) {
	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Store(true)
	}))
	defer target.Close()
	for _, test := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		}},
		{"large response", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, strings.Repeat(" ", 3<<20))
		}},
		{"null response", func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, "null")
		}},
		{"misconfigured proxy path", http.NotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(test.handler)
			defer server.Close()
			client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: testToken})
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Route(t.Context(), maps.RouteRequest{Waypoints: []maps.Point{{Lat: -1}, {Lon: 36}}})
			if !errors.Is(err, maps.ErrUnavailable) || redirected.Load() {
				t.Fatalf("expected a bounded failure, got %v", err)
			}
		})
	}
}

func TestNewClientValidationAndEndpointPolicy(t *testing.T) {
	cases := []struct {
		name string
		cfg  maps.Config
		ok   bool
	}{
		{"https ok", maps.Config{BaseURL: "https://maps.example.org", Token: testToken}, true},
		{"loopback http ok", maps.Config{BaseURL: "http://127.0.0.1:8086", Token: testToken}, true},
		{"ipv6 loopback http ok", maps.Config{BaseURL: "http://[::1]:8086", Token: testToken}, true},
		{"public http rejected", maps.Config{BaseURL: "http://maps.example.org", Token: testToken}, false},
		{"private http rejected by default", maps.Config{BaseURL: "http://maps:8080", Token: testToken}, false},
		{"private http docker service allowed when opted in", maps.Config{BaseURL: "http://maps:8080", Token: testToken, AllowPrivateHTTP: true}, true},
		{"private http rfc1918 allowed when opted in", maps.Config{BaseURL: "http://10.0.1.5:8080", Token: testToken, AllowPrivateHTTP: true}, true},
		{"public http still rejected with AllowPrivateHTTP", maps.Config{BaseURL: "http://maps.example.org", Token: testToken, AllowPrivateHTTP: true}, false},
		{"imds link-local rejected even with AllowPrivateHTTP", maps.Config{BaseURL: "http://169.254.169.254", Token: testToken, AllowPrivateHTTP: true}, false},
		{"short token rejected", maps.Config{BaseURL: "https://maps.example.org", Token: "short"}, false},
		{"space in token rejected", maps.Config{BaseURL: "https://maps.example.org", Token: testToken + " x"}, false},
		{"negative timeout rejected", maps.Config{BaseURL: "https://maps.example.org", Token: testToken, Timeout: -time.Second}, false},
		{"excessive timeout rejected", maps.Config{BaseURL: "https://maps.example.org", Token: testToken, Timeout: 31 * time.Second}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, err := maps.NewClient(tc.cfg)
			if tc.ok && err != nil {
				t.Fatalf("expected valid config, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("expected error for %+v", tc.cfg)
			}
			if client != nil {
				client.CloseIdleConnections()
			}
		})
	}
}

func TestLoadToken(t *testing.T) {
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(testToken+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tok, err := maps.LoadToken("", tokenFile)
	if err != nil || tok != testToken {
		t.Fatalf("expected token from file, got %q, %v", tok, err)
	}
	tok, err = maps.LoadToken(testToken, "")
	if err != nil || tok != testToken {
		t.Fatalf("expected literal token, got %q, %v", tok, err)
	}
	if _, err := maps.LoadToken(testToken, tokenFile); err == nil {
		t.Fatal("expected error when both token and tokenFile are set")
	}
	if _, err := maps.LoadToken("", dir); err == nil {
		t.Fatal("expected error when tokenFile is a directory")
	}
	if _, err := maps.LoadToken("", filepath.Join(dir, "missing")); err == nil {
		t.Fatal("expected error for missing file")
	}
	oversized := filepath.Join(dir, "big")
	if err := os.WriteFile(oversized, []byte(strings.Repeat("a", 300)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := maps.LoadToken("", oversized); err == nil {
		t.Fatal("expected error for oversized token file")
	}
}

func TestClientStatusMappingsAndProbes(t *testing.T) {
	var nextStatus atomic.Int32
	var nextBody atomic.Value
	nextBody.Store(`{}`)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Ensure cookie jar was stripped and no cookies are ever sent back.
		if r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected cookie leaked: %q", r.Header.Get("Cookie"))
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "should-not-persist"})
		switch r.URL.Path {
		case "/healthz", "/readyz":
			w.WriteHeader(int(nextStatus.Load()))
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(int(nextStatus.Load()))
			fmt.Fprint(w, nextBody.Load().(string))
		}
	}))
	defer server.Close()

	jar, _ := cookiejar.New(nil)
	client, err := maps.NewClient(maps.Config{
		BaseURL:    server.URL,
		Token:      testToken,
		HTTPClient: &http.Client{Jar: jar},
	})
	if err != nil {
		t.Fatal(err)
	}

	nextStatus.Store(http.StatusNoContent)
	if err := client.Health(t.Context()); err != nil {
		t.Fatalf("expected healthy, got %v", err)
	}
	if err := client.Ready(t.Context()); err != nil {
		t.Fatalf("expected ready, got %v", err)
	}
	nextStatus.Store(http.StatusServiceUnavailable)
	if err := client.Ready(t.Context()); !errors.Is(err, maps.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on 503 readyz, got %v", err)
	}

	req := maps.RouteRequest{Waypoints: []maps.Point{{Lat: -1.29, Lon: 36.82}, {Lat: -1.26, Lon: 36.80}}}
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{http.StatusBadRequest, `{"code":"invalid_input"}`, maps.ErrInvalidInput},
		{http.StatusRequestEntityTooLarge, `{"code":"request_too_large"}`, maps.ErrInvalidInput},
		{http.StatusUnsupportedMediaType, `{"code":"json_required"}`, maps.ErrInvalidInput},
		{http.StatusUnauthorized, `{"code":"unauthorized"}`, maps.ErrUnauthorized},
		{http.StatusForbidden, `{"code":"forbidden"}`, maps.ErrUnauthorized},
		{http.StatusNotFound, `{"code":"no_result"}`, maps.ErrNoResult},
		{http.StatusNotFound, `{"code":"other"}`, maps.ErrUnavailable},
		{http.StatusTooManyRequests, `{"code":"busy"}`, maps.ErrBusy},
		{http.StatusNotImplemented, `{"code":"not_configured"}`, maps.ErrNotConfigured},
		{http.StatusInternalServerError, `{"code":"internal_error"}`, maps.ErrUnavailable},
		{http.StatusServiceUnavailable, `{"code":"unavailable"}`, maps.ErrUnavailable},
		{http.StatusOK, `not-json`, maps.ErrUnavailable},
	} {
		nextStatus.Store(int32(tc.status))
		nextBody.Store(tc.body)
		_, err := client.Route(t.Context(), req)
		if !errors.Is(err, tc.want) {
			t.Fatalf("status %d body %s: got %v, want %v", tc.status, tc.body, err, tc.want)
		}
	}

	// Nil / zero-value client fails closed without panicking.
	var nilClient *maps.Client
	if _, err := nilClient.Route(t.Context(), req); !errors.Is(err, maps.ErrNotConfigured) {
		t.Fatalf("nil client: got %v, want ErrNotConfigured", err)
	}
	if err := nilClient.Health(t.Context()); !errors.Is(err, maps.ErrNotConfigured) {
		t.Fatalf("nil client health: got %v, want ErrNotConfigured", err)
	}
}

func TestClientConcurrencyAndContextCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"distance_meters":1200,"duration_seconds":180,"legs":[{"distance_meters":1200,"duration_seconds":180,"shape":"abc"}]}`)
	}))
	defer server.Close()

	client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: testToken})
	if err != nil {
		t.Fatal(err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.Route(canceled, maps.RouteRequest{
		Waypoints: []maps.Point{{Lat: -1.29, Lon: 36.82}, {Lat: -1.26, Lon: 36.80}},
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			route, err := client.Route(t.Context(), maps.RouteRequest{
				Waypoints: []maps.Point{{Lat: -1.29, Lon: 36.82}, {Lat: -1.26, Lon: 36.80}},
			})
			if err != nil {
				errs <- err
				return
			}
			if route.DistanceMeters != 1200 {
				errs <- fmt.Errorf("unexpected distance %d", route.DistanceMeters)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
