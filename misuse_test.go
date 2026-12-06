package maps_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

// A nil context must never panic (net/http panics on a nil context); it is
// treated as context.Background().
func TestNilContextDoesNotPanic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"distance_meters":1200,"duration_seconds":180,"legs":[{"distance_meters":1200,"duration_seconds":180,"shape":"abc"}]}`)
	}))
	defer server.Close()

	client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Health(nil); err != nil {
		t.Fatalf("health with nil context: %v", err)
	}
	if err := client.Ready(nil); err != nil {
		t.Fatalf("ready with nil context: %v", err)
	}
	route, err := client.Route(nil, maps.RouteRequest{
		Waypoints: []maps.Point{{Lat: -1.29, Lon: 36.82}, {Lat: -1.26, Lon: 36.80}},
	})
	if err != nil || route.DistanceMeters != 1200 {
		t.Fatalf("route with nil context: %+v, %v", route, err)
	}
	// A typed-nil custom transport must fall back to the default transport.
	typedNil, err := maps.NewClient(maps.Config{
		BaseURL: server.URL, Token: testToken,
		HTTPClient: &http.Client{Transport: (*http.Transport)(nil)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := typedNil.Health(nil); err != nil {
		t.Fatalf("health with typed-nil transport: %v", err)
	}
}

// A 200 response with a structurally impossible body ({} for a route) is a
// broken proxy/stub, not a zero-value route.
func TestEmptySuccessPayloadIsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	defer server.Close()
	client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Route(t.Context(), maps.RouteRequest{
		Waypoints: []maps.Point{{Lat: -1.29, Lon: 36.82}, {Lat: -1.26, Lon: 36.80}},
	}); !errors.Is(err, maps.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for empty route payload, got %v", err)
	}
}

func TestLoadTokenToleratesBomAndWhitespace(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "token")
	if err := os.WriteFile(file, []byte("\ufeff"+testToken+"  \r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := maps.LoadToken("", file); err != nil || tok != testToken {
		t.Fatalf("BOM/whitespace file token: %q, %v", tok, err)
	}
	if tok, err := maps.LoadToken("  "+testToken+"\n", ""); err != nil || tok != testToken {
		t.Fatalf("padded literal token: %q, %v", tok, err)
	}
	// Trimming must not smuggle an internal-space token through.
	if _, err := maps.LoadToken(testToken+" x", ""); err == nil {
		t.Fatal("expected internal-space token to be rejected")
	}
}

func TestTrailingDotLoopbackEndpoints(t *testing.T) {
	for _, raw := range []string{"http://localhost.:8086", "http://127.0.0.1.:8086", "http://[::1]:8086"} {
		if _, err := maps.NewClient(maps.Config{BaseURL: raw, Token: testToken}); err != nil {
			t.Fatalf("expected %s to be accepted as loopback: %v", raw, err)
		}
	}
	// A missing scheme is the most common endpoint typo; the error must say so.
	if _, err := maps.NewClient(maps.Config{BaseURL: "127.0.0.1:8086", Token: testToken}); err == nil {
		t.Fatal("expected scheme-less endpoint to be rejected")
	}
}
