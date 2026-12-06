package engine_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/engine"
)

func TestEngineRejectsInvalidInputsDirectly(t *testing.T) {
	eng, err := engine.New(engine.Config{ValhallaURL: "http://127.0.0.1:1", PhotonURL: "http://127.0.0.1:1", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	one := []maps.Point{{Lat: -1.29, Lon: 36.82}}
	if _, err := eng.Match(ctx, maps.MatchRequest{Trace: one}); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("match with 1 point: %v", err)
	}
	many := make([]maps.Point, 11)
	if _, err := eng.Matrix(ctx, maps.MatrixRequest{Sources: many, Targets: many}); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("matrix with 121 pairs: %v", err)
	}
	if _, err := eng.Search(ctx, maps.SearchRequest{Query: "a"}); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("search with 1-char query: %v", err)
	}
	if _, err := eng.Reverse(ctx, maps.Point{Lat: 91, Lon: 36}); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("reverse with lat 91: %v", err)
	}
	// Nil contexts and a nil engine receiver must not panic.
	if eng.Ready(nil) {
		t.Fatal("dead upstream must not report ready")
	}
	var nilEngine *engine.Engine
	if nilEngine.Ready(ctx) {
		t.Fatal("nil engine must not report ready")
	}
	if _, err := nilEngine.Route(ctx, maps.RouteRequest{Waypoints: []maps.Point{{Lat: -1, Lon: 36}, {Lat: -1.1, Lon: 36.1}}}); !errors.Is(err, maps.ErrNotConfigured) {
		t.Fatalf("nil engine route: %v", err)
	}
}

func TestEngineRejectsMalformedValhallaShapes(t *testing.T) {
	var body string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer upstream.Close()
	eng, err := engine.New(engine.Config{ValhallaURL: upstream.URL, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	pts := []maps.Point{{Lat: -1.2921, Lon: 36.8219}, {Lat: -1.2647, Lon: 36.8019}}
	cases := map[string]string{
		"undecodable shape":      `{"trip":{"summary":{"length":1,"time":10},"legs":[{"summary":{"length":1,"time":10},"shape":"abc"}]}}`,
		"maneuver index too big": `{"trip":{"summary":{"length":1,"time":10},"legs":[{"summary":{"length":1,"time":10},"shape":"??AA","maneuvers":[{"length":1,"time":10,"instruction":"x","begin_shape_index":0,"end_shape_index":9}]}]}}`,
	}
	for name, raw := range cases {
		body = raw
		if _, err := eng.Route(t.Context(), maps.RouteRequest{Waypoints: pts}); !errors.Is(err, maps.ErrUnavailable) {
			t.Fatalf("%s: got %v, want ErrUnavailable", name, err)
		}
	}
}

func TestEngineCapsUpstreamTextAndFiltersCountryCode(t *testing.T) {
	longName := strings.Repeat("a", 600)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"features":[{"geometry":{"type":"Point","coordinates":[36.81,-1.28]},"properties":{"name":%q,"countrycode":"KEN","osm_id":-5}}]}`, longName)
	}))
	defer upstream.Close()
	eng, err := engine.New(engine.Config{ValhallaURL: "http://127.0.0.1:1", PhotonURL: upstream.URL, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	places, err := eng.Search(t.Context(), maps.SearchRequest{Query: "Nairobi"})
	if err != nil {
		t.Fatal(err)
	}
	if len(places) != 1 {
		t.Fatalf("expected 1 place, got %+v", places)
	}
	if got := utf8.RuneCountInString(places[0].Name); got != 512 {
		t.Fatalf("upstream name not capped: %d runes", got)
	}
	if places[0].CountryCode != "" {
		t.Fatalf("3-letter country code must be filtered, got %q", places[0].CountryCode)
	}
	if places[0].OSMID != 0 {
		t.Fatalf("negative osm_id must be clamped, got %d", places[0].OSMID)
	}
}
