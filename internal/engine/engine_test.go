package engine_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/engine"
)

func TestEngineNewValidation(t *testing.T) {
	if _, err := engine.New(engine.Config{ValhallaURL: "http://example.com", Timeout: time.Second}); err == nil {
		t.Fatal("expected error for public HTTP Valhalla URL")
	}
	if _, err := engine.New(engine.Config{ValhallaURL: "http://127.0.0.1:8002", PhotonURL: "http://example.com", Timeout: time.Second}); err == nil {
		t.Fatal("expected error for public HTTP Photon URL")
	}
	if _, err := engine.New(engine.Config{ValhallaURL: "http://127.0.0.1:8002", Timeout: 0}); err == nil {
		t.Fatal("expected error for zero timeout")
	}
	if _, err := engine.New(engine.Config{ValhallaURL: "http://127.0.0.1:8002", Timeout: 16 * time.Second}); err == nil {
		t.Fatal("expected error for timeout > 15s")
	}
}

func TestEngineValhallaEdgeCases(t *testing.T) {
	var body atomic.Value
	var status atomic.Int32
	status.Store(http.StatusOK)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			w.WriteHeader(int(status.Load()))
			return
		}
		w.WriteHeader(int(status.Load()))
		fmt.Fprint(w, body.Load().(string))
	}))
	defer upstream.Close()

	eng, err := engine.New(engine.Config{ValhallaURL: upstream.URL, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	pts := []maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}}

	// Error codes: 440/442/445 -> ErrNoResult; 154/156 -> ErrInvalidInput; 999 -> ErrUnavailable.
	status.Store(http.StatusBadRequest)
	for _, tc := range []struct {
		code int
		want error
	}{
		{440, maps.ErrNoResult},
		{442, maps.ErrNoResult},
		{445, maps.ErrNoResult},
		{154, maps.ErrInvalidInput},
		{156, maps.ErrInvalidInput},
		{999, maps.ErrUnavailable},
	} {
		body.Store(fmt.Sprintf(`{"error_code":%d}`, tc.code))
		if _, err := eng.Route(t.Context(), maps.RouteRequest{Waypoints: pts}); !errors.Is(err, tc.want) {
			t.Fatalf("valhalla code %d: got %v, want %v", tc.code, err, tc.want)
		}
	}

	// Malformed or out-of-bounds responses fail closed with ErrUnavailable.
	status.Store(http.StatusOK)
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"negative length", `{"trip":{"summary":{"length":-1,"time":10},"legs":[{"summary":{"length":1,"time":10},"shape":"a"}]}}`},
		{"excessive time", `{"trip":{"summary":{"length":1,"time":99999999},"legs":[{"summary":{"length":1,"time":10},"shape":"a"}]}}`},
		{"missing shape", `{"trip":{"summary":{"length":1,"time":10},"legs":[{"summary":{"length":1,"time":10},"shape":""}]}}`},
		{"bad maneuver indices", `{"trip":{"summary":{"length":1,"time":10},"legs":[{"summary":{"length":1,"time":10},"shape":"a","maneuvers":[{"length":1,"time":10,"instruction":"x","begin_shape_index":3,"end_shape_index":1}]}]}}`},
		{"wrong leg count", `{"trip":{"summary":{"length":1,"time":10},"legs":[{"summary":{"length":1,"time":10},"shape":"a"},{"summary":{"length":1,"time":10},"shape":"b"}]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body.Store(tc.raw)
			if _, err := eng.Route(t.Context(), maps.RouteRequest{Waypoints: pts}); !errors.Is(err, maps.ErrUnavailable) {
				t.Fatalf("expected ErrUnavailable, got %v", err)
			}
		})
	}

	// Matrix partial null cell (duration present, distance nil) must fail closed.
	body.Store(`{"sources_to_targets":{"durations":[[100]],"distances":[[null]]}}`)
	if _, err := eng.Matrix(t.Context(), maps.MatrixRequest{Sources: pts[:1], Targets: pts[:1]}); !errors.Is(err, maps.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for half-null matrix cell, got %v", err)
	}

	// Matrix dimension mismatch fails closed.
	body.Store(`{"sources_to_targets":{"durations":[[100,200]],"distances":[[1.0]]}}`)
	if _, err := eng.Matrix(t.Context(), maps.MatrixRequest{Sources: pts[:1], Targets: pts[:1]}); !errors.Is(err, maps.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for mismatched matrix dimensions, got %v", err)
	}
}

func TestEnginePhotonFeaturesAndConcurrentReady(t *testing.T) {
	var valhallaReady atomic.Bool
	var photonReady atomic.Bool
	valhallaReady.Store(true)
	photonReady.Store(true)

	valhalla := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" && valhallaReady.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer valhalla.Close()

	photon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			if photonReady.Load() {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		case "/api":
			if r.URL.Query().Get("bbox") != "33.900000,-4.720000,41.910000,5.510000" {
				t.Errorf("unexpected bbox query: %q", r.URL.Query().Get("bbox"))
			}
			if r.URL.Query().Get("lang") != "en" {
				t.Errorf("unexpected lang query: %q", r.URL.Query().Get("lang"))
			}
			// Includes: 1 invalid geometry (skipped), 1 out-of-range coord (skipped),
			// 1 county-fallback feature with control char sanitized, and 1 valid street fallback.
			fmt.Fprint(w, `{"features":[
				{"geometry":{"type":"LineString","coordinates":[36.8,-1.2]},"properties":{"name":"Skip"}},
				{"geometry":{"type":"Point","coordinates":[200,-1.2]},"properties":{"name":"OutOfRange"}},
				{"geometry":{"type":"Point","coordinates":[36.8019,-1.2647]},"properties":{"name":"Westlands\nClinic","county":"Nairobi County","postcode":"00100","countrycode":"ke"}},
				{"geometry":{"type":"Point","coordinates":[36.8219,-1.2921]},"properties":{"street":"Kenyatta Avenue","housenumber":"12","district":"Central","countrycode":"KE"}}
			]}`)
		case "/reverse":
			fmt.Fprint(w, `{"features":[]}`)
		}
	}))
	defer photon.Close()

	eng, err := engine.New(engine.Config{ValhallaURL: valhalla.URL, PhotonURL: photon.URL, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}

	if !eng.Ready(t.Context()) {
		t.Fatal("expected ready when both engines are up")
	}
	photonReady.Store(false)
	if eng.Ready(t.Context()) {
		t.Fatal("expected not ready when photon is down")
	}
	photonReady.Store(true)
	valhallaReady.Store(false)
	if eng.Ready(t.Context()) {
		t.Fatal("expected not ready when valhalla is down")
	}

	places, err := eng.Search(t.Context(), maps.SearchRequest{
		Query: "Westlands",
		BBox:  &maps.KenyaBounds,
		Lang:  "en",
		Limit: 2,
	})
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if len(places) != 2 {
		t.Fatalf("expected 2 valid places, got %+v", places)
	}
	if places[0].Name != "WestlandsClinic" || places[0].Locality != "Nairobi County" ||
		places[0].County != "Nairobi County" || places[0].Postcode != "00100" || places[0].CountryCode != "KE" {
		t.Fatalf("unexpected first place: %+v", places[0])
	}
	if places[1].Name != "Kenyatta Avenue 12" || places[1].Locality != "Central" {
		t.Fatalf("unexpected second place: %+v", places[1])
	}

	if _, err := eng.Reverse(t.Context(), maps.Point{Lat: -1.29, Lon: 36.82}); !errors.Is(err, maps.ErrNoResult) {
		t.Fatalf("expected ErrNoResult for empty reverse result, got %v", err)
	}
}
