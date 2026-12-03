package engine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/engine"
)

func TestValhallaRouteAlternates(t *testing.T) {
	const primary = `{"summary":{"length":1.25,"time":62.5},"units":"kilometers","legs":[{"summary":{"length":1.25,"time":62.5},"shape":"??AA"}]}`
	const alternate = `{"trip":{"summary":{"length":1.915,"time":82},"units":"kilometers","legs":[{"summary":{"length":1.915,"time":82},"shape":"??BB"}]}}`
	const badAlternate = `{"trip":{"summary":{"length":1,"time":82},"units":"miles","legs":[{"summary":{"length":1,"time":82},"shape":"??BB"}]}}`
	points := []maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}}

	for _, tc := range []struct {
		name       string
		method     string
		count      int
		alternates string
		wantCount  int
		wantError  error
	}{
		{"one found", "route", 2, alternate, 1, nil},
		{"two found", "route", 2, alternate + "," + alternate, 2, nil},
		{"limit result count", "route", 1, alternate + "," + badAlternate, 1, nil},
		{"none found", "route", 2, "", 0, nil},
		{"malformed units", "route", 1, badAlternate, 0, maps.ErrUnavailable},
		{"ordinary route unchanged", "route", 0, badAlternate, 0, nil},
		{"trace discontinuities unchanged", "trace_route", 0, badAlternate, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var raw map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/"+tc.method || string(raw["units"]) != `"kilometers"` {
					t.Errorf("unexpected Valhalla request: %s %s %+v", r.Method, r.URL.Path, raw)
				}
				wantCount := ""
				if tc.count > 0 {
					wantCount = fmt.Sprint(tc.count)
				}
				if count := string(raw["alternates"]); count != wantCount {
					t.Errorf("alternates=%q, want %q", count, wantCount)
				}
				if tc.alternates == "" {
					fmt.Fprintf(w, `{"trip":%s}`, primary)
				} else {
					fmt.Fprintf(w, `{"trip":%s,"alternates":[%s]}`, primary, tc.alternates)
				}
			}))
			defer upstream.Close()
			eng, err := engine.New(engine.Config{ValhallaURL: upstream.URL, Timeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			var route maps.Route
			if tc.method == "trace_route" {
				route, err = eng.Match(t.Context(), maps.MatchRequest{Trace: points})
			} else {
				route, err = eng.Route(t.Context(), maps.RouteRequest{Waypoints: points, Alternates: tc.count})
			}
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("got %v, want %v", err, tc.wantError)
			}
			if err != nil {
				return
			}
			if route.DistanceMeters != 1250 || route.DurationSeconds != 63 || len(route.Alternates) != tc.wantCount {
				t.Fatalf("unexpected route: %+v", route)
			}
			for _, alt := range route.Alternates {
				if alt.DistanceMeters != 1915 || alt.DurationSeconds != 82 || len(alt.Legs) != 1 || alt.Legs[0].Shape != "??BB" || len(alt.Alternates) != 0 {
					t.Errorf("unexpected alternate: %+v", alt)
				}
			}
		})
	}
}

func TestValhallaSnap(t *testing.T) {
	const near = `{"correlated_lat":-1.292,"correlated_lon":36.8219,"way_id":42,"side_of_street":"right"}`
	const far = `{"correlated_lat":-1.2821,"correlated_lon":36.8219,"way_id":43,"side_of_street":"left"}`
	const bad = `{"correlated_lat":-1.292,"way_id":44,"side_of_street":"left"}`
	for _, tc := range []struct {
		name      string
		raw       string
		distance  int
		wantError error
	}{
		{"nearest regardless of order", `[{"edges":[` + far + "," + bad + "," + near + `]}]`, 0, nil},
		{"filtered edge not selected", `[{"edges":[],"filtered_edges":[` + near + `]}]`, 0, maps.ErrNoResult},
		{"no candidate", `[{"edges":null,"nodes":null}]`, 0, maps.ErrNoResult},
		{"cap on displacement", `[{"edges":[` + near + `]}]`, 10, maps.ErrNoResult},
		{"malformed count", `[]`, 0, maps.ErrUnavailable},
		{"malformed edge", `[{"edges":[` + bad + `]}]`, 0, maps.ErrUnavailable},
		{"malformed location", `[{}]`, 0, maps.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := maps.Point{Lat: -1.2921, Lon: 36.8219}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Locations []maps.Point `json:"locations"`
					Costing   string       `json:"costing"`
					Verbose   *bool        `json:"verbose"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/locate" || req.Costing != "motorcycle" || req.Verbose == nil || *req.Verbose || len(req.Locations) != 1 || req.Locations[0] != origin {
					t.Errorf("unexpected Valhalla locate request: %s %s %+v", r.Method, r.URL.Path, req)
				}
				fmt.Fprint(w, tc.raw)
			}))
			defer upstream.Close()
			eng, err := engine.New(engine.Config{ValhallaURL: upstream.URL, Timeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			result, err := eng.Snap(t.Context(), maps.SnapRequest{Location: origin, Profile: maps.Motorcycle, MaxDistanceMeters: tc.distance})
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("got %v, want %v", err, tc.wantError)
			}
			if err == nil && (result.Location != (maps.Point{Lat: -1.292, Lon: 36.8219}) || result.DistanceMeters != 11 || result.OSMWayID != 42 || result.SideOfStreet != "right") {
				t.Fatalf("unexpected snap: %+v", result)
			}
		})
	}
}
