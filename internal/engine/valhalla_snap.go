package engine

import (
	"context"
	"encoding/json"
	"math"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

type valhallaSnapLocation struct {
	Edges json.RawMessage `json:"edges"`
}

type valhallaSnapEdge struct {
	Lat          *float64 `json:"correlated_lat"`
	Lon          *float64 `json:"correlated_lon"`
	WayID        int64    `json:"way_id"`
	SideOfStreet string   `json:"side_of_street"`
}

// Snap asks Valhalla for routable candidates for one point and returns the
// nearest geometric correlation within the caller's distance tolerance.
func (e *Engine) Snap(ctx context.Context, input maps.SnapRequest) (maps.SnapResult, error) {
	if err := input.Validate(); err != nil {
		return maps.SnapResult{}, err
	}
	verbose := false
	request := valhallaRequest{
		Locations: []maps.Point{input.Location}, Costing: input.Profile,
		Units: "kilometers", Verbose: &verbose,
	}
	var response []*valhallaSnapLocation
	if err := e.callValhalla(ctx, "locate", request, &response); err != nil {
		return maps.SnapResult{}, err
	}
	if len(response) != 1 || response[0] == nil {
		return maps.SnapResult{}, maps.ErrUnavailable
	}
	var edges []valhallaSnapEdge
	if json.Unmarshal(response[0].Edges, &edges) != nil {
		return maps.SnapResult{}, maps.ErrUnavailable
	}
	if len(edges) == 0 {
		return maps.SnapResult{}, maps.ErrNoResult
	}

	maxDistance := input.MaxDistanceMeters
	if maxDistance == 0 {
		maxDistance = maps.DefaultSnapDistanceMeters
	}
	var result maps.SnapResult
	best := math.Inf(1)
	valid := false
	for _, edge := range edges {
		if edge.Lat == nil || edge.Lon == nil {
			continue
		}
		point := maps.Point{Lat: *edge.Lat, Lon: *edge.Lon}
		distance, err := maps.HaversineMeters(input.Location, point)
		if err != nil {
			continue
		}
		valid = true
		if distance > float64(maxDistance) || distance >= best {
			continue
		}
		side := edge.SideOfStreet
		if side != "left" && side != "right" && side != "neither" {
			side = ""
		}
		result = maps.SnapResult{Location: point, DistanceMeters: int64(math.Round(distance)), OSMWayID: max(edge.WayID, 0), SideOfStreet: side}
		best = distance
	}
	if !valid {
		return maps.SnapResult{}, maps.ErrUnavailable
	}
	if math.IsInf(best, 1) {
		return maps.SnapResult{}, maps.ErrNoResult
	}
	return result, nil
}
