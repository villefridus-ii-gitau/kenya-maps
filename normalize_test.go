package maps_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func TestProfileNormalizeAliases(t *testing.T) {
	cases := map[maps.Profile]maps.Profile{
		"":               "",
		"auto":           maps.Auto,
		"AUTO":           maps.Auto,
		" Auto ":         maps.Auto,
		"car":            maps.Auto,
		"driving":        maps.Auto,
		"motorcycle":     maps.Motorcycle,
		"motorbike":      maps.Motorcycle,
		"motor-scooter":  maps.MotorScooter,
		"motorscooter":   maps.MotorScooter,
		"scooter":        maps.MotorScooter,
		"lorry":          maps.Truck,
		"TRUCK ":         maps.Truck,
		"bike":           maps.Bicycle,
		"cycling":        maps.Bicycle,
		"walk":           maps.Pedestrian,
		"Walking":        maps.Pedestrian,
		"on_foot":        maps.Pedestrian,
		"motor__scooter": maps.MotorScooter,
	}
	for in, want := range cases {
		got, err := in.Normalize()
		if err != nil || got != want {
			t.Fatalf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := maps.Profile("airplane").Normalize(); !errors.Is(err, maps.ErrInvalidInput) ||
		!strings.Contains(err.Error(), "motor_scooter") {
		t.Fatalf("unknown profile error must list valid profiles, got %v", err)
	}
	// Canonical wire validation stays strict; only client methods normalize.
	if err := maps.Profile("car").Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected canonical Validate to reject alias, got %v", err)
	}
}

func TestNormalizeLangCode(t *testing.T) {
	for in, want := range map[string]string{
		"":        "",
		"en":      "en",
		"EN":      "en",
		" en ":    "en",
		"en-US":   "en",
		"en_US":   "en",
		"sw-KE-x": "sw",
	} {
		got, err := maps.NormalizeLangCode(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeLangCode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"e", "eng", "e1", "english"} {
		if _, err := maps.NormalizeLangCode(bad); !errors.Is(err, maps.ErrInvalidInput) {
			t.Fatalf("NormalizeLangCode(%q): expected ErrInvalidInput, got %v", bad, err)
		}
	}
}

// Client methods (not Validate) normalize before sending.
func TestClientNormalizesForgivingSpellings(t *testing.T) {
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/route":
			_, _ = w.Write([]byte(`{"distance_meters":1,"duration_seconds":1,"legs":[{"distance_meters":1,"duration_seconds":1,"shape":"?"}]}`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()

	client, err := maps.NewClient(maps.Config{BaseURL: server.URL, Token: testToken})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	pts := []maps.Point{{Lat: -1.29, Lon: 36.82}, {Lat: -1.26, Lon: 36.80}}
	if _, err := client.Route(ctx, maps.RouteRequest{Waypoints: pts, Profile: " Car "}); err != nil {
		t.Fatal(err)
	}
	if bodies[0]["profile"] != "auto" {
		t.Fatalf("route profile not normalized: %v", bodies[0])
	}
	if _, err := client.Search(ctx, maps.SearchRequest{Query: "Nairobi", Lang: "EN-us"}); err != nil {
		t.Fatal(err)
	}
	if bodies[1]["lang"] != "en" {
		t.Fatalf("search lang not normalized: %v", bodies[1])
	}
	if _, err := client.Geocode(ctx, maps.GeocodeRequest{
		Locality: "Nairobi", CountryCode: " ke ", Lang: "SW", Layers: []string{" City "},
	}); err != nil {
		t.Fatal(err)
	}
	if bodies[2]["country_code"] != "KE" || bodies[2]["lang"] != "sw" ||
		bodies[2]["layers"].([]any)[0] != "city" {
		t.Fatalf("geocode fields not normalized: %v", bodies[2])
	}
	// Duplicates that only appear after normalization are still rejected.
	if _, err := client.Geocode(ctx, maps.GeocodeRequest{
		Locality: "Nairobi", Layers: []string{"City", "city"},
	}); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected duplicate-after-normalize rejection, got %v", err)
	}
	if _, err := client.Route(ctx, maps.RouteRequest{Waypoints: pts, Profile: "hovercraft"}); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected unknown alias rejection, got %v", err)
	}
	if len(bodies) != 3 {
		t.Fatalf("rejected requests must not reach the server, %d bodies", len(bodies))
	}
}
