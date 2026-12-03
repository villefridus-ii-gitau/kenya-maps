package sdk_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/villefridus-ii-gitau/kenya-maps/sdk/go"
)

func TestSDKFacadeRoundTrip(t *testing.T) {
	const tok = "sdk-facade-test-token-0123456789abcdefghijkl"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusNoContent)
		case "/v1/route":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"distance_meters":4200,"duration_seconds":480,"legs":[{"distance_meters":4200,"duration_seconds":480,"shape":"abc"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := sdk.NewClient(sdk.Config{BaseURL: srv.URL, Token: tok})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Health(t.Context()); err != nil {
		t.Fatalf("health failed: %v", err)
	}
	route, err := client.Route(t.Context(), sdk.RouteRequest{
		Profile:   sdk.Auto,
		Waypoints: []sdk.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}},
	})
	if err != nil || route.DistanceMeters != 4200 {
		t.Fatalf("unexpected route %+v, %v", route, err)
	}
	if err := sdk.ValidateToken(tok); err != nil {
		t.Fatalf("ValidateToken failed: %v", err)
	}
	if got, err := sdk.LoadToken(tok, ""); err != nil || got != tok {
		t.Fatalf("LoadToken failed: %q, %v", got, err)
	}
	if d, err := sdk.HaversineMeters(sdk.Point{Lat: -1.2921, Lon: 36.8219}, sdk.Point{Lat: -1.2647, Lon: 36.8019}); err != nil || d <= 0 {
		t.Fatalf("HaversineMeters failed: %v, %v", d, err)
	}
	if _, err := sdk.DecodePolyline6(""); err == nil {
		t.Fatal("expected DecodePolyline6 error on empty input")
	}
}
