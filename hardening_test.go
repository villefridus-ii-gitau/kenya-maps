package maps_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/api"
)

type stubBackend struct {
	readyCalls atomic.Int32
	readyOK    atomic.Bool
	readyDelay time.Duration
	panicRoute bool
}

func (s *stubBackend) Route(context.Context, maps.RouteRequest) (maps.Route, error) {
	if s.panicRoute {
		panic("sensitive coordinate -1.2921,36.8219")
	}
	return maps.Route{
		TravelTime: maps.TravelTime{DistanceMeters: 500, DurationSeconds: 60},
		Legs:       []maps.Leg{{TravelTime: maps.TravelTime{DistanceMeters: 500, DurationSeconds: 60}, Shape: "abc"}},
	}, nil
}

func (s *stubBackend) Matrix(context.Context, maps.MatrixRequest) (maps.Matrix, error) {
	return maps.Matrix{}, nil
}

func (s *stubBackend) Match(context.Context, maps.MatchRequest) (maps.Route, error) {
	return maps.Route{}, nil
}

func (s *stubBackend) Search(context.Context, maps.SearchRequest) ([]maps.Place, error) {
	return []maps.Place{}, nil
}

func (s *stubBackend) Reverse(context.Context, maps.Point) (maps.Place, error) {
	return maps.Place{}, maps.ErrNoResult
}

func (s *stubBackend) Ready(ctx context.Context) bool {
	s.readyCalls.Add(1)
	if s.readyDelay > 0 {
		select {
		case <-time.After(s.readyDelay):
		case <-ctx.Done():
			return false
		}
	}
	return s.readyOK.Load()
}

func TestTokenRotationAndPrivacySafeLogging(t *testing.T) {
	const (
		primary  = "primary-rotation-token-0123456789abcdefghijk"
		previous = "previous-rotation-token-9876543210zyxwvutsrq"
	)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	backend := &stubBackend{}
	backend.readyOK.Store(true)

	handler, err := api.NewWithOptions(api.Options{
		Backend:     backend,
		Tokens:      []string{primary, previous},
		Concurrency: 4,
		Logger:      logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	// Both primary and previous tokens authenticate cleanly.
	for _, tok := range []string{primary, previous} {
		client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: tok})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Search(t.Context(), maps.SearchRequest{Query: "Private Clinic Westlands"}); err != nil {
			t.Fatalf("token failed: %v", err)
		}
	}

	// Case-insensitive Bearer scheme with sanitized X-Request-Id header.
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/search", strings.NewReader(`{"query":"Kenyatta Hospital"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+primary)
	req.Header.Set("X-Request-Id", "bad id with spaces; injected")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for lowercase bearer, got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" ||
		resp.Header.Get("Referrer-Policy") != "no-referrer" ||
		resp.Header.Get("Content-Security-Policy") == "" ||
		resp.Header.Get("X-Request-Id") == "" ||
		strings.Contains(resp.Header.Get("X-Request-Id"), " ") {
		t.Fatalf("missing or unsanitized security headers: %+v", resp.Header)
	}

	// Valid caller-supplied X-Request-Id is echoed back unchanged; CRLF is replaced.
	for _, tc := range []struct {
		in   string
		echo bool
	}{
		{"req_2026-12-01.abc", true},
		{"bad\r\nid", false},
	} {
		rec := httptest.NewRecorder()
		hreq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		hreq.Header.Set("X-Request-Id", tc.in)
		handler.ServeHTTP(rec, hreq)
		gotID := rec.Header().Get("X-Request-Id")
		if tc.echo && gotID != tc.in {
			t.Fatalf("expected echoed request id %q, got %q", tc.in, gotID)
		}
		if !tc.echo && (gotID == "" || gotID == tc.in || strings.ContainsAny(gotID, "\r\n")) {
			t.Fatalf("expected sanitized replacement request id, got %q", gotID)
		}
	}

	// Structured logs must never contain search queries or bearer tokens.
	logs := logBuf.String()
	for _, secret := range []string{primary, previous, "Private Clinic Westlands", "Kenyatta Hospital"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs leaked sensitive value %q: %s", secret, logs)
		}
	}
}

func TestPanicRecoverySanitizesResponseAndLogs(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	backend := &stubBackend{panicRoute: true}

	handler, err := api.NewWithOptions(api.Options{
		Backend:     backend,
		Tokens:      []string{testToken},
		Concurrency: 2,
		Logger:      logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Route(t.Context(), maps.RouteRequest{
		Waypoints: []maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}},
	})
	if !errors.Is(err, maps.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable on recovered panic, got %v", err)
	}
	if strings.Contains(logBuf.String(), "-1.2921") {
		t.Fatalf("panic log leaked coordinate: %s", logBuf.String())
	}
}

func TestReadyProbeCoalescingAndCaching(t *testing.T) {
	backend := &stubBackend{readyDelay: 40 * time.Millisecond}
	backend.readyOK.Store(true)

	handler, err := api.NewWithOptions(api.Options{
		Backend:       backend,
		Tokens:        []string{testToken},
		Concurrency:   2,
		ReadyCacheTTL: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := server.Client().Get(server.URL + "/readyz")
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Errorf("expected 204, got %d", resp.StatusCode)
			}
		}()
	}
	wg.Wait()

	if calls := backend.readyCalls.Load(); calls != 1 {
		t.Fatalf("expected 1 coalesced/cached readiness call, got %d", calls)
	}
}
