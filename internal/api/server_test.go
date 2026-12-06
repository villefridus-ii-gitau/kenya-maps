package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/api"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/engine"
)

const token = "test-only-token-0123456789abcdefghijklmnopqrstuvwxyz"

var waypoints = []maps.Point{{Lat: -1.28, Lon: 36.81}, {Lat: -1.31, Lon: 36.83}}

func TestProviderContracts(t *testing.T) {
	const trip = `{"trip":{"summary":{"length":2.345,"time":166.2},"legs":[{"summary":{"length":2.345,"time":166.2},"shape":"??A?A?","maneuvers":[{"length":2.345,"time":166.2,"instruction":"Head east.","begin_shape_index":0,"end_shape_index":2}]}]}}`
	const features = `{"features":[{"geometry":{"type":"Point","coordinates":[36.81,-1.28]},"properties":{"name":"Test facility","city":"Nairobi","countrycode":"KE","osm_id":123,"osm_type":"N"}}]}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("gateway credentials reached an upstream")
		}
		switch r.URL.Path {
		case "/route", "/trace_route", "/sources_to_targets":
			var body map[string]any
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil ||
				body["costing"] != "auto" || body["units"] != "kilometers" || r.URL.RawQuery != "" {
				t.Errorf("invalid routing request for %s", r.URL.Path)
			}
			switch r.URL.Path {
			case "/sources_to_targets":
				if body["verbose"] != false {
					t.Error("matrix request should select the concise response")
				}
				fmt.Fprint(w, `{"sources_to_targets":{"durations":[[166.2,null]],"distances":[[2.345,null]]}}`)
			case "/trace_route":
				if body["shape_match"] != "map_snap" || body["shape"] == nil {
					t.Error("missing trace settings")
				}
				fmt.Fprint(w, trip)
			default:
				if body["directions_type"] != "instructions" || body["date_time"] == nil || body["locations"] == nil {
					t.Error("missing route settings")
				}
				fmt.Fprint(w, trip)
			}
		case "/api":
			if r.URL.Query().Get("q") != "Test & Clinic" || r.URL.Query().Get("lat") != "-1.280000" {
				t.Error("search text or location wasn't encoded correctly")
			}
			fmt.Fprint(w, features)
		case "/reverse":
			if r.URL.Query().Get("lon") != "36.810000" {
				t.Error("reverse geocoder received an unexpected longitude")
			}
			fmt.Fprint(w, features)
		case "/status":
			fmt.Fprint(w, `{"status":"ok"}`)
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	client, server := start(t, upstream.URL, upstream.URL, 2)
	ctx := t.Context()

	request := maps.RouteRequest{Waypoints: waypoints, IncludeDirections: true, DepartNow: true}
	route, err := client.Route(ctx, request)
	if err != nil || route.DistanceMeters != 2345 || route.DurationSeconds != 166 ||
		len(route.Legs) != 1 || len(route.Legs[0].Maneuvers) != 1 {
		t.Fatalf("unexpected route %+v, %v", route, err)
	}
	matrix, err := client.Matrix(ctx, maps.MatrixRequest{Sources: waypoints[:1], Targets: waypoints})
	if err != nil || len(matrix.Rows) != 1 || len(matrix.Rows[0]) != 2 ||
		matrix.Rows[0][0] == nil || *matrix.Rows[0][0] != route.TravelTime || matrix.Rows[0][1] != nil {
		t.Fatalf("unexpected matrix %+v, %v", matrix, err)
	}
	matched, err := client.Match(ctx, maps.MatchRequest{Trace: waypoints})
	if err != nil || matched.DurationSeconds != 166 {
		t.Fatalf("unexpected match %+v, %v", matched, err)
	}
	places, err := client.Search(ctx, maps.SearchRequest{Query: " Test & Clinic ", Near: &waypoints[0]})
	if err != nil || len(places) != 1 || places[0].Location != waypoints[0] || places[0].OSMID != 123 {
		t.Fatalf("unexpected search %+v, %v", places, err)
	}
	place, err := client.Reverse(ctx, waypoints[0])
	if err != nil || place != places[0] {
		t.Fatalf("unexpected reverse search %+v, %v", place, err)
	}
	response, err := server.Client().Get(server.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("readiness returned %d", response.StatusCode)
	}
}

func TestAuthenticationAndValidation(t *testing.T) {
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	defer backend.Close()
	_, server := start(t, backend.URL, "", 1)
	cases := []struct {
		name, auth, contentType, body string
		status                        int
	}{
		{"unauthenticated", "", "application/json", "{}", 401},
		{"wrong media type", token, "text/plain", "{}", 415},
		{"too large", token, "application/json", strings.Repeat(" ", 33<<10), 413},
		{"unknown field", token, "application/json", `{"waypoints":[{"lat":0,"lon":0},{"lat":1,"lon":1}],"bogus":1}`, 400},
		{"missing coordinates", token, "application/json", `{"waypoints":[{"lat":0},{"lat":1,"lon":1}]}`, 400},
		{"unknown point field", token, "application/json", `{"waypoints":[{"lat":0,"lon":0,"alt":1},{"lat":1,"lon":1}]}`, 400},
		{"trailing value", token, "application/json", `{"waypoints":[{"lat":0,"lon":0},{"lat":1,"lon":1}]} {}`, 400},
		{"invalid profile", token, "application/json", `{"waypoints":[{"lat":0,"lon":0},{"lat":1,"lon":1}],"profile":"invalid"}`, 400},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, server.URL+"/v1/route", strings.NewReader(test.body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", test.contentType)
			if test.auth != "" {
				request.Header.Set("Authorization", "Bearer "+test.auth)
			}
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != test.status || response.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("got %d, want %d with no-store", response.StatusCode, test.status)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("upstream called %d times", calls.Load())
	}
}

func TestUnavailableAndBusy(t *testing.T) {
	entered := make(chan struct{}, 1)
	resume := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-resume:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error_code":442,"error":"private location details"}`)
	}))
	defer upstream.Close()
	client, _ := start(t, upstream.URL, "", 1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	request := maps.RouteRequest{Waypoints: waypoints}
	first := make(chan error, 1)
	go func() {
		_, err := client.Route(ctx, request)
		first <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first request didn't reach upstream")
	}
	_, busy := client.Route(ctx, request)
	close(resume)
	if !errors.Is(busy, maps.ErrBusy) {
		t.Fatalf("overloaded request returned %v", busy)
	}
	if err := <-first; !errors.Is(err, maps.ErrNoResult) || strings.Contains(err.Error(), "private location details") {
		t.Fatalf("no route error leaked provider details or used wrong type: %v", err)
	}
	if _, err := client.Search(ctx, maps.SearchRequest{Query: "clinic"}); !errors.Is(err, maps.ErrNotConfigured) {
		t.Fatalf("unconfigured search returned %v", err)
	}
}

func start(t *testing.T, valhalla, photon string, limit int) (*maps.Client, *httptest.Server) {
	t.Helper()
	backend, err := engine.New(engine.Config{ValhallaURL: valhalla, PhotonURL: photon, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := api.New(backend, token, limit)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return client, server
}
