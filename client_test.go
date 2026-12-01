package maps_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	maps "github.com/mwangigitau/kenya-maps"
)

func TestClientRejectsRedirectsAndOversizedResponses(t *testing.T) {
	const token = "test-only-token-0123456789abcdefghijklmnopqrstuvwxyz"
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
			client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: token})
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
