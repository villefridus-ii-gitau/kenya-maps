package api_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mwangigitau/kenya-maps/internal/api"
)

type recoveringReadinessBackend struct {
	api.Backend
	probeCount atomic.Uint32
}

func (b *recoveringReadinessBackend) Ready(context.Context) bool {
	if b.probeCount.Add(1) == 1 {
		panic("fixture-only upstream failure detail")
	}
	return true
}

func newReadinessTestHandler(t *testing.T, backend api.Backend, logger *slog.Logger) http.Handler {
	t.Helper()
	handler, err := api.NewWithOptions(api.Options{
		Backend:       backend,
		Tokens:        []string{token},
		Concurrency:   1,
		ReadyCacheTTL: -1,
		Logger:        logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestReadinessFailureDoesNotStopServing(t *testing.T) {
	backend := &recoveringReadinessBackend{}
	var logs bytes.Buffer
	handler := newReadinessTestHandler(t, backend, slog.New(slog.NewJSONHandler(&logs, nil)))

	for _, tc := range []struct {
		path string
		code int
		body string
	}{
		{"/readyz", http.StatusServiceUnavailable, "{\"code\":\"unavailable\"}\n"},
		{"/healthz", http.StatusNoContent, ""},
		{"/readyz", http.StatusNoContent, ""},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != tc.code || w.Body.String() != tc.body {
			t.Fatalf("%s: got %d %q; want %d %q", tc.path, w.Code, w.Body.String(), tc.code, tc.body)
		}
	}
	if n := backend.probeCount.Load(); n != 2 {
		t.Fatalf("expected two readiness calls; got %d", n)
	}
	if strings.Contains(logs.String(), "fixture-only") {
		t.Fatal("provider failure details reached access logs")
	}
}

func TestRequestLogsUseBoundedRouteLabels(t *testing.T) {
	var logs bytes.Buffer
	handler := newReadinessTestHandler(t, &recoveringReadinessBackend{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	for _, tc := range []struct {
		method string
		path   string
		code   int
	}{
		{http.MethodGet, "/healthz?query=sample-query", http.StatusNoContent},
		{http.MethodGet, "/sample-address", http.StatusNotFound},
		{"SAMPLEMETHOD", "/healthz", http.StatusMethodNotAllowed},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != tc.code {
			t.Fatalf("%s %s: got %d; want %d", tc.method, tc.path, w.Code, tc.code)
		}
	}
	got := logs.String()
	for _, label := range []string{`"path":"/healthz"`, `"path":"unmatched"`, `"method":"OTHER"`} {
		if !strings.Contains(got, label) {
			t.Errorf("missing stable access-log label %s: %s", label, got)
		}
	}
	for _, v := range []string{"sample-query", "sample-address", "SAMPLEMETHOD"} {
		if strings.Contains(got, v) {
			t.Errorf("raw value %q reached access logs", v)
		}
	}
}
