package maps_test

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func TestPointValidationAndUnmarshal(t *testing.T) {
	valid := []maps.Point{
		{Lat: -1.2921, Lon: 36.8219},
		{Lat: -90, Lon: -180},
		{Lat: 90, Lon: 180},
		{Lat: 0, Lon: 0},
	}
	for _, p := range valid {
		if err := p.Validate(); err != nil {
			t.Fatalf("expected valid point %+v, got %v", p, err)
		}
	}

	invalid := []maps.Point{
		{Lat: 90.0001, Lon: 0},
		{Lat: -90.0001, Lon: 0},
		{Lat: 0, Lon: 180.0001},
		{Lat: 0, Lon: -180.0001},
		{Lat: math.NaN(), Lon: 36.8},
		{Lat: -1.29, Lon: math.NaN()},
		{Lat: math.Inf(1), Lon: 36.8},
		{Lat: -1.29, Lon: math.Inf(-1)},
	}
	for _, p := range invalid {
		if err := p.Validate(); !errors.Is(err, maps.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %+v, got %v", p, err)
		}
	}

	for _, raw := range []string{
		`{}`,
		`{"lat":-1.29}`,
		`{"lon":36.82}`,
		`{"lat":-1.29,"lon":36.82,"alt":1700}`,
		`{"lat":91,"lon":36.82}`,
		`{"lat":"bad","lon":36.82}`,
	} {
		var p maps.Point
		if err := json.Unmarshal([]byte(raw), &p); err == nil {
			t.Fatalf("expected unmarshal error for %s, got %+v", raw, p)
		}
	}

	var ok maps.Point
	if err := json.Unmarshal([]byte(`{"lat":-1.2921,"lon":36.8219}`), &ok); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok.Lat != -1.2921 || ok.Lon != 36.8219 {
		t.Fatalf("unexpected point %+v", ok)
	}
}

func TestBoundingBoxValidationAndUnmarshal(t *testing.T) {
	if err := maps.KenyaBounds.Validate(); err != nil {
		t.Fatalf("KenyaBounds must be valid: %v", err)
	}

	invalid := []maps.BoundingBox{
		{MinLon: 37, MinLat: -1, MaxLon: 36, MaxLat: 0},
		{MinLon: 36, MinLat: 0, MaxLon: 37, MaxLat: -1},
		{MinLon: 36, MinLat: -1, MaxLon: 36, MaxLat: 0},
		{MinLon: -181, MinLat: -1, MaxLon: 37, MaxLat: 0},
		{MinLon: 36, MinLat: math.NaN(), MaxLon: 37, MaxLat: 0},
	}
	for _, b := range invalid {
		if err := b.Validate(); !errors.Is(err, maps.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %+v, got %v", b, err)
		}
	}

	for _, raw := range []string{
		`{}`,
		`{"min_lon":33.9,"min_lat":-4.7,"max_lon":41.9}`,
		`{"min_lon":33.9,"min_lat":-4.7,"max_lon":41.9,"max_lat":5.5,"extra":1}`,
		`{"min_lon":41.9,"min_lat":-4.7,"max_lon":33.9,"max_lat":5.5}`,
	} {
		var b maps.BoundingBox
		if err := json.Unmarshal([]byte(raw), &b); err == nil {
			t.Fatalf("expected error for %s, got %+v", raw, b)
		}
	}

	var decoded maps.BoundingBox
	if err := json.Unmarshal([]byte(`{"min_lon":33.9,"min_lat":-4.72,"max_lon":41.91,"max_lat":5.51}`), &decoded); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decoded != maps.KenyaBounds {
		t.Fatalf("got %+v, want %+v", decoded, maps.KenyaBounds)
	}
}

func TestRequestValidations(t *testing.T) {
	nairobi := maps.Point{Lat: -1.2921, Lon: 36.8219}
	westlands := maps.Point{Lat: -1.2647, Lon: 36.8019}

	for _, p := range []maps.Profile{"", maps.Auto, maps.Motorcycle, maps.MotorScooter, maps.Truck, maps.Bicycle, maps.Pedestrian} {
		if err := p.Validate(); err != nil {
			t.Fatalf("expected valid profile %q, got %v", p, err)
		}
	}
	if err := maps.Profile("airplane").Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for unknown profile, got %v", err)
	}

	if err := (maps.RouteRequest{Waypoints: []maps.Point{nairobi}}).Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for 1 waypoint, got %v", err)
	}
	tooManyWaypoints := make([]maps.Point, maps.MaxWaypoints+1)
	if err := (maps.RouteRequest{Waypoints: tooManyWaypoints}).Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for >MaxWaypoints, got %v", err)
	}

	sources11 := make([]maps.Point, 11)
	targets10 := make([]maps.Point, 10)
	if err := (maps.MatrixRequest{Sources: sources11, Targets: targets10}).Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for 110 matrix pairs, got %v", err)
	}
	if err := (maps.MatrixRequest{Sources: []maps.Point{nairobi}, Targets: []maps.Point{{Lat: 95, Lon: 36}}}).Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid target coordinate, got %v", err)
	}
	if err := (maps.MatrixRequest{Sources: []maps.Point{nairobi}, Targets: []maps.Point{westlands}}).Validate(); err != nil {
		t.Fatalf("expected valid matrix request, got %v", err)
	}

	if err := (maps.MatchRequest{Trace: []maps.Point{nairobi}}).Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for 1 trace point, got %v", err)
	}
	if err := (maps.MatchRequest{Trace: make([]maps.Point, maps.MaxTracePoints+1)}).Validate(); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for >MaxTracePoints, got %v", err)
	}

	badSearches := []maps.SearchRequest{
		{Query: "a"},
		{Query: "   a   "},
		{Query: strings.Repeat(" ", maps.MaxRawQueryBytes) + "ab"},
		{Query: strings.Repeat("a", maps.MaxQueryBytes+1)},
		{Query: "Nairobi\nHospital"},
		{Query: "Nairobi\x00"},
		{Query: string([]byte{0xff, 0xfe, 'a', 'b'})},
		{Query: "Nairobi", Limit: -1},
		{Query: "Nairobi", Limit: maps.MaxPlaces + 1},
		{Query: "Nairobi", Near: &maps.Point{Lat: 99, Lon: 36}},
		{Query: "Nairobi", BBox: &maps.BoundingBox{MinLon: 40, MinLat: 0, MaxLon: 35, MaxLat: 1}},
		{Query: "Nairobi", Lang: "EN"},
		{Query: "Nairobi", Lang: "eng"},
		{Query: "Nairobi", Lang: "e1"},
	}
	for i, req := range badSearches {
		if err := req.Validate(); !errors.Is(err, maps.ErrInvalidInput) {
			t.Fatalf("case %d: expected ErrInvalidInput for %+v, got %v", i, req, err)
		}
	}

	goodSearch := maps.SearchRequest{
		Query: "Kenyatta National Hospital",
		Near:  &nairobi,
		BBox:  &maps.KenyaBounds,
		Lang:  "en",
		Limit: 5,
	}
	if err := goodSearch.Validate(); err != nil {
		t.Fatalf("expected valid search request, got %v", err)
	}
}

func TestHaversineMeters(t *testing.T) {
	nairobi := maps.Point{Lat: -1.2921, Lon: 36.8219}
	mombasa := maps.Point{Lat: -4.0435, Lon: 39.6682}

	zero, err := maps.HaversineMeters(nairobi, nairobi)
	if err != nil || zero != 0 {
		t.Fatalf("expected 0m for identical points, got %v, %v", zero, err)
	}
	dist, err := maps.HaversineMeters(nairobi, mombasa)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Great-circle Nairobi to Mombasa is ~440 km.
	if dist < 435_000 || dist > 445_000 {
		t.Fatalf("unexpected Nairobi-Mombasa distance %.1fm", dist)
	}
	if _, err := maps.HaversineMeters(maps.Point{Lat: 99, Lon: 0}, mombasa); !errors.Is(err, maps.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid point, got %v", err)
	}
}

func TestDecodePolyline6(t *testing.T) {
	want := []maps.Point{
		{Lat: -1.292100, Lon: 36.821900},
		{Lat: -1.286400, Lon: 36.817200},
		{Lat: -1.264700, Lon: 36.801900},
	}
	encoded := encodePolyline6(want)
	got, err := maps.DecodePolyline6(encoded)
	if err != nil {
		t.Fatalf("DecodePolyline6 failed: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d points, want %d", len(got), len(want))
	}
	for i := range want {
		if math.Abs(got[i].Lat-want[i].Lat) > 1e-6 || math.Abs(got[i].Lon-want[i].Lon) > 1e-6 {
			t.Fatalf("point %d: got %+v, want %+v", i, got[i], want[i])
		}
	}

	for _, bad := range []string{
		"",
		"!", // below '?' (63)
		"\x7f",
		"~", // incomplete continuation byte
		strings.Repeat("~", 20),
	} {
		if _, err := maps.DecodePolyline6(bad); !errors.Is(err, maps.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %q, got %v", bad, err)
		}
	}
}

func encodePolyline6(points []maps.Point) string {
	var b strings.Builder
	var prevLat, prevLon int64
	writeVal := func(v int64) {
		var u uint64
		if v < 0 {
			u = uint64(^((v) << 1))
		} else {
			u = uint64(v << 1)
		}
		for u >= 0x20 {
			b.WriteByte(byte((0x20 | (u & 0x1f)) + 63))
			u >>= 5
		}
		b.WriteByte(byte(u + 63))
	}
	for _, p := range points {
		lat := int64(math.Round(p.Lat * 1e6))
		lon := int64(math.Round(p.Lon * 1e6))
		writeVal(lat - prevLat)
		writeVal(lon - prevLon)
		prevLat, prevLon = lat, lon
	}
	return b.String()
}
