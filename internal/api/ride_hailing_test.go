package api_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func TestRideHailingGateway(t *testing.T) {
	const features = `{"features":[{"geometry":{"type":"Point","coordinates":[36.81,-1.28]},"properties":{"name":"Kenya fixture","city":"Nairobi","osm_key":"amenity","osm_value":"hospital"}}]}`
	const trip = `{"units":"kilometers","summary":{"length":2.345,"time":166.2},"legs":[{"summary":{"length":2.345,"time":166.2},"shape":"??AA"}]}`
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("gateway credentials must not reach upstream")
		}
		switch r.URL.Path {
		case "/structured":
			if r.URL.Query().Get("city") != "Nairobi" {
				t.Error("structured locality was not passed as Photon city")
			}
			fmt.Fprint(w, features)
		case "/reverse":
			if r.URL.Query().Get("radius") == "" {
				t.Error("reverse radius missing")
			}
			fmt.Fprint(w, features)
		case "/locate":
			fmt.Fprint(w, `[{"edges":[{"correlated_lat":-1.28,"correlated_lon":36.81,"way_id":42,"side_of_street":"right"}]}]`)
		case "/route":
			var body struct{ Alternates int }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Alternates != 1 {
				t.Error("route alternatives were not requested upstream")
			}
			fmt.Fprintf(w, `{"trip":%s,"alternates":[{"trip":%s}]}`, trip, trip)
		default:
			t.Errorf("unexpected upstream path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client, gateway := start(t, upstream.URL, upstream.URL, 2)
	ctx := t.Context()

	geocoded, err := client.Geocode(ctx, maps.GeocodeRequest{CountryCode: "KE", Locality: "Nairobi"})
	if err != nil || len(geocoded) != 1 || geocoded[0].OSMKey != "amenity" || geocoded[0].DistanceMeters != nil {
		t.Fatalf("structured geocoding returned %+v, %v", geocoded, err)
	}
	nearby, err := client.ReverseSearch(ctx, maps.ReverseSearchRequest{Location: waypoints[0], RadiusMeters: 120})
	if err != nil || len(nearby) != 1 || nearby[0].DistanceMeters == nil || *nearby[0].DistanceMeters != 0 {
		t.Fatalf("reverse search did not preserve zero distance: %+v, %v", nearby, err)
	}
	snap, err := client.Snap(ctx, maps.SnapRequest{Location: waypoints[0]})
	if err != nil || snap.Location != waypoints[0] || snap.OSMWayID != 42 || snap.DistanceMeters != 0 {
		t.Fatalf("road snap returned %+v, %v", snap, err)
	}
	route, err := client.Route(ctx, maps.RouteRequest{Waypoints: waypoints, Alternates: 1})
	if err != nil || len(route.Alternates) != 1 || route.Alternates[0].DistanceMeters != 2345 {
		t.Fatalf("route alternatives returned %+v, %v", route, err)
	}
	for _, path := range []string{"geocode", "reverse-search", "snap"} {
		req, err := http.NewRequestWithContext(ctx, "POST", gateway.URL+"/v1/"+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for _, auth := range []bool{false, true} {
			if auth {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := gateway.Client().Do(req.Clone(ctx))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if (!auth && resp.StatusCode != 401) || (auth && resp.StatusCode != 400) {
				t.Fatalf("%s authentication=%v: got HTTP %d", path, auth, resp.StatusCode)
			}
			// Recreate the consumed body before the authenticated replay.
			req.Body, _ = req.GetBody()
		}
	}
	if got := upstreamCalls.Load(); got != 4 {
		t.Fatalf("invalid or unauthorized requests reached upstream: got %d calls", got)
	}

	routingOnly, _ := start(t, upstream.URL, "", 2)
	if _, err := routingOnly.Geocode(ctx, maps.GeocodeRequest{Locality: "Nairobi"}); !errors.Is(err, maps.ErrNotConfigured) {
		t.Fatalf("routing-only server returned %v, want ErrNotConfigured", err)
	}
}
