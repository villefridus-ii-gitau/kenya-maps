package engine_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/api"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/engine"
)

const geocodeFixtureToken = "0123456789abcdefghijklmnopqrstuvwxyz"

func TestPhotonGeocodingThroughGateway(t *testing.T) {
	photon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet {
			t.Errorf("unexpected Photon method %s", r.Method)
		}
		switch r.URL.Path {
		case "/structured":
			expected := map[string]string{
				"countrycode": "KE", "state": "Nairobi", "county": "Nairobi County", "city": "Nairobi",
				"postcode": "00100", "district": "CBD", "housenumber": "12", "street": "Kenyatta Avenue",
				"lat": "-1.2921234", "lon": "36.8219", "bbox": "33.9,-4.72,41.91,5.51", "lang": "sw", "limit": "5",
			}
			for key, want := range expected {
				if got := q.Get(key); got != want {
					t.Errorf("Photon %s=%q, want %q", key, got, want)
				}
			}
			if !reflect.DeepEqual(q["layer"], []string{"house", "street"}) || q.Has("q") {
				t.Errorf("unexpected structured query %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"features":[{"geometry":{"type":"Point","coordinates":[36.8219,-1.2921]},"properties":{"street":"Kenyatta Avenue","housenumber":"12","city":"Nairobi","osm_type":"N","osm_id":123,"osm_key":"building","osm_value":"yes"}}]}`)
		case "/reverse":
			switch q.Get("radius") {
			case "":
				// Legacy reverse does not send a radius and never returns new metadata.
				if q.Get("limit") != "1" || len(q["layer"]) != 0 {
					t.Errorf("legacy request changed: %v", q)
				}
			case "0.25":
				if q.Get("lat") != "-1.2921" || q.Get("lon") != "36.8219" || q.Get("lang") != "en" || q.Get("limit") != "4" ||
					!reflect.DeepEqual(q["layer"], []string{"street", "other"}) {
					t.Errorf("unexpected reverse query %v", q)
				}
			case "0.5":
				if q.Get("limit") != "5" {
					t.Errorf("default upstream limit changed: %v", q)
				}
				fmt.Fprint(w, `{"features":[]}`)
				return
			default:
				t.Errorf("unexpected radius %q", q.Get("radius"))
			}
			fmt.Fprint(w, `{"features":[
				{"geometry":{"type":"Point","coordinates":[36.8219,-1.2921]},"properties":{"name":"Matched road","osm_key":"highway","osm_value":"service"}},
				{"geometry":{"type":"Point","coordinates":[36.8229,-1.2921]},"properties":{"name":"Nearby landmark","osm_key":"amenity","osm_value":"marketplace"}},
				{"geometry":{"type":"Point","coordinates":[36.8319,-1.2921]},"properties":{"name":"Too far"}}
			]}`)
		default:
			t.Errorf("unexpected Photon path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer photon.Close()
	eng, err := engine.New(engine.Config{ValhallaURL: photon.URL, PhotonURL: photon.URL, Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := api.New(eng, geocodeFixtureToken, 2)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, body string, status int) []byte {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+geocodeFixtureToken)
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != status {
			t.Fatalf("%s: status=%d; want %d, body %s", path, recorder.Code, status, recorder.Body.String())
		}
		return recorder.Body.Bytes()
	}
	var places []maps.Place
	raw := post("/v1/geocode", `{"country_code":"ke","region":"Nairobi","county":"Nairobi County","locality":"Nairobi","postcode":"00100","district":"CBD","house_number":"12","street":" Kenyatta Avenue ","near":{"lat":-1.2921234,"lon":36.8219},"bbox":{"min_lon":33.9,"min_lat":-4.72,"max_lon":41.91,"max_lat":5.51},"lang":"sw","layers":["house","street"]}`, http.StatusOK)
	if err := json.Unmarshal(raw, &places); err != nil || len(places) != 1 || places[0].Name != "Kenyatta Avenue 12" ||
		places[0].OSMKey != "building" || places[0].OSMValue != "yes" || places[0].DistanceMeters != nil {
		t.Fatalf("bad structured response: %s (%v)", raw, err)
	}
	raw = post("/v1/reverse-search", `{"location":{"lat":-1.2921,"lon":36.8219},"radius_meters":250,"lang":"en","layers":["street","other"],"limit":4}`, http.StatusOK)
	if err := json.Unmarshal(raw, &places); err != nil || len(places) != 2 ||
		places[0].DistanceMeters == nil || *places[0].DistanceMeters != 0 ||
		places[1].DistanceMeters == nil || *places[1].DistanceMeters != 111 || places[1].OSMValue != "marketplace" {
		t.Fatalf("bad radius-filtered response: %s (%v)", raw, err)
	}
	raw = post("/v1/reverse-search", `{"location":{"lat":0,"lon":0}}`, http.StatusOK)
	if strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("expected empty list: %s", raw)
	}
	raw = post("/v1/reverse", `{"lat":-1.2921,"lon":36.8219}`, http.StatusOK)
	if strings.Contains(string(raw), "osm_key") || strings.Contains(string(raw), "distance_meters") {
		t.Fatalf("legacy wire response changed: %s", raw)
	}
	post("/v1/reverse-search", `{}`, http.StatusBadRequest)
	post("/v1/reverse-search", `{"location":null}`, http.StatusBadRequest)
	post("/v1/reverse-search", `{"location":{"lat":0,"lon":0},"unexpected":true}`, http.StatusBadRequest)
	post("/v1/reverse-search", `{"location":{"lat":0,"lon":0},"radius_meters":50001}`, http.StatusBadRequest)
	post("/v1/geocode", `{"country_code":"KE","street":" "}`, http.StatusBadRequest)
	post("/v1/geocode", `{"street":"Kenyatta Avenue","layers":["street","street"]}`, http.StatusBadRequest)
	post("/v1/geocode", `{"street":"Kenyatta Avenue","layers":["street&limit=99"]}`, http.StatusBadRequest)
}
