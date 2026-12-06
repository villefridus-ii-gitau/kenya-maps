package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/api"
)

// Panicking backend doubles: Ready panics in the probe goroutine, Search
// returns a nil slice with a nil error.
type misuseBackend struct{ panicReady bool }

func (m *misuseBackend) Route(context.Context, maps.RouteRequest) (maps.Route, error) {
	return maps.Route{}, nil
}
func (m *misuseBackend) Matrix(context.Context, maps.MatrixRequest) (maps.Matrix, error) {
	return maps.Matrix{}, nil
}
func (m *misuseBackend) Match(context.Context, maps.MatchRequest) (maps.Route, error) {
	return maps.Route{}, nil
}
func (m *misuseBackend) Search(context.Context, maps.SearchRequest) ([]maps.Place, error) {
	return nil, nil
}
func (m *misuseBackend) Reverse(context.Context, maps.Point) (maps.Place, error) {
	return maps.Place{}, nil
}
func (m *misuseBackend) Ready(context.Context) bool {
	if m.panicReady {
		panic("backend exploded")
	}
	return true
}

func doRequest(t *testing.T, method, url, auth, body string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, strings.TrimSpace(string(raw))
}

func TestPanickingReadyBackendDoesNotCrashServer(t *testing.T) {
	handler, err := api.NewWithOptions(api.Options{
		Backend: &misuseBackend{panicReady: true}, Tokens: []string{token}, Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	status, _, body := doRequest(t, http.MethodGet, server.URL+"/readyz", "", "")
	if status != http.StatusServiceUnavailable || body != `{"code":"unavailable"}` {
		t.Fatalf("panicking readiness: got %d %s", status, body)
	}
	// The process (and handler) must still be alive afterwards.
	status, _, _ = doRequest(t, http.MethodGet, server.URL+"/healthz", "", "")
	if status != http.StatusNoContent {
		t.Fatalf("healthz after panic: got %d", status)
	}
}

func TestServerToleratesBearerWhitespaceAndTrailingSlashes(t *testing.T) {
	handler, err := api.NewWithOptions(api.Options{
		Backend: &misuseBackend{}, Tokens: []string{token}, Concurrency: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	for _, auth := range []string{
		"Bearer " + token,
		"Bearer  " + token,
		"Bearer\t" + token,
		"bearer " + token,
	} {
		status, _, body := doRequest(t, http.MethodPost, server.URL+"/v1/search/", auth, `{"query":"ab"}`)
		if status != http.StatusOK || body != `[]` {
			t.Fatalf("auth %q with trailing slash: got %d %s (nil slice must marshal as [])", auth, status, body)
		}
	}
}

func TestServerJSONNotFoundAndMethodNotAllowed(t *testing.T) {
	handler, err := api.NewWithOptions(api.Options{
		Backend: &misuseBackend{}, Tokens: []string{token}, Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	status, header, body := doRequest(t, http.MethodGet, server.URL+"/v1/rout", "", "")
	if status != http.StatusNotFound || body != `{"code":"not_found"}` ||
		!strings.Contains(header.Get("Content-Type"), "application/json") {
		t.Fatalf("unknown path: got %d %q content-type %q", status, body, header.Get("Content-Type"))
	}
	status, header, body = doRequest(t, http.MethodGet, server.URL+"/v1/route", "", "")
	if status != http.StatusMethodNotAllowed || body != `{"code":"method_not_allowed"}` || header.Get("Allow") != "POST" {
		t.Fatalf("wrong method: got %d %q allow %q", status, body, header.Get("Allow"))
	}
	status, _, _ = doRequest(t, http.MethodPost, server.URL+"/healthz", "", "")
	if status != http.StatusMethodNotAllowed {
		t.Fatalf("POST /healthz: got %d, want 405", status)
	}
}

func TestServerRejectsDuplicateJSONKeys(t *testing.T) {
	handler, err := api.NewWithOptions(api.Options{
		Backend: &misuseBackend{}, Tokens: []string{token}, Concurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	for name, body := range map[string]string{
		"exact duplicate":  `{"query":"first","query":"second"}`,
		"case duplicate":   `{"query":"first","Query":"second"}`,
		"nested duplicate": `{"query":"ab","near":{"lat":0,"lat":1,"lon":2}}`,
	} {
		status, _, respBody := doRequest(t, http.MethodPost, server.URL+"/v1/search", "Bearer "+token, body)
		if status != http.StatusBadRequest || respBody != `{"code":"invalid_json"}` {
			t.Fatalf("%s: got %d %s, want 400 invalid_json", name, status, respBody)
		}
	}
	// A well-formed request still works.
	status, _, _ := doRequest(t, http.MethodPost, server.URL+"/v1/search", "Bearer "+token, `{"query":"ab"}`)
	if status != http.StatusOK {
		t.Fatalf("valid request after duplicates: got %d", status)
	}
}
