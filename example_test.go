package maps_test

import (
	"fmt"
	"math"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func ExampleHaversineMeters() {
	nairobi := maps.Point{Lat: -1.2921, Lon: 36.8219}
	westlands := maps.Point{Lat: -1.2647, Lon: 36.8019}
	meters, err := maps.HaversineMeters(nairobi, westlands)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%.0f m\n", math.Round(meters/100)*100)
	// Output: 3800 m
}

func ExampleDecodePolyline6() {
	encoded := encodePolyline6([]maps.Point{
		{Lat: -1.292100, Lon: 36.821900},
		{Lat: -1.286400, Lon: 36.817200},
	})
	points, err := maps.DecodePolyline6(encoded)
	if err != nil {
		panic(err)
	}
	fmt.Printf("%d points: (%.4f, %.4f)\n", len(points), points[0].Lat, points[0].Lon)
	// Output: 2 points: (-1.2921, 36.8219)
}
