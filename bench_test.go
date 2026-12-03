package maps_test

import (
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func BenchmarkHaversineMeters(b *testing.B) {
	a := maps.Point{Lat: -1.2921, Lon: 36.8219}
	c := maps.Point{Lat: -4.0435, Lon: 39.6682}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := maps.HaversineMeters(a, c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodePolyline6(b *testing.B) {
	pts := make([]maps.Point, 100)
	for i := range pts {
		pts[i] = maps.Point{
			Lat: -1.2921 + float64(i)*0.0005,
			Lon: 36.8219 + float64(i)*0.0004,
		}
	}
	encoded := encodePolyline6(pts)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := maps.DecodePolyline6(encoded); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSearchRequestValidate(b *testing.B) {
	near := maps.Point{Lat: -1.2921, Lon: 36.8219}
	req := maps.SearchRequest{
		Query: "Kenyatta National Hospital, Nairobi",
		Near:  &near,
		BBox:  &maps.KenyaBounds,
		Lang:  "en",
		Limit: 5,
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := req.Validate(); err != nil {
			b.Fatal(err)
		}
	}
}
