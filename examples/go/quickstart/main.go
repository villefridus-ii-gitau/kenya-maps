package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func main() {
	baseURL := os.Getenv("KENYA_MAPS_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8086"
	}
	token, err := maps.LoadToken(os.Getenv("KENYA_MAPS_TOKEN"), os.Getenv("KENYA_MAPS_TOKEN_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	client, err := maps.NewClient(maps.Config{
		BaseURL: baseURL,
		Token:   token,
		Timeout: 2 * time.Second,
	})
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	route, err := client.Route(ctx, maps.RouteRequest{
		Profile: maps.Auto,
		Waypoints: []maps.Point{
			{Lat: -1.2921, Lon: 36.8219}, // Nairobi CBD
			{Lat: -1.2647, Lon: 36.8019}, // Westlands
		},
		IncludeDirections: true,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Distance: %d m, ETA: %d s, Legs: %d\n", route.DistanceMeters, route.DurationSeconds, len(route.Legs))
}
