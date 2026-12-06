package engine

import (
	"context"
	"encoding/json"
	"math"
	"net/http"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/httpx"
)

type valhallaRequest struct {
	Locations      []maps.Point `json:"locations,omitempty"`
	Sources        []maps.Point `json:"sources,omitempty"`
	Targets        []maps.Point `json:"targets,omitempty"`
	Shape          []maps.Point `json:"shape,omitempty"`
	ShapeMatch     string       `json:"shape_match,omitempty"`
	Costing        maps.Profile `json:"costing"`
	Units          string       `json:"units"`
	DirectionsType string       `json:"directions_type,omitempty"`
	Alternates     int          `json:"alternates,omitempty"`
	ShapeFormat    string       `json:"shape_format,omitempty"`
	Verbose        *bool        `json:"verbose,omitempty"`
	DateTime       *struct {
		Type int `json:"type"`
	} `json:"date_time,omitempty"`
}

type valhallaSummary struct {
	Length *float64 `json:"length"`
	Time   *float64 `json:"time"`
}

func (s valhallaSummary) travelTime() (maps.TravelTime, error) {
	// Bound unexpected upstream values before rounding or converting to integers.
	if s.Length == nil || s.Time == nil || !bounded(*s.Length, 100000) || !bounded(*s.Time, 30*24*3600) {
		return maps.TravelTime{}, maps.ErrUnavailable
	}
	return maps.TravelTime{
		DistanceMeters:  int64(math.Round(*s.Length * 1000)),
		DurationSeconds: int64(math.Round(*s.Time)),
	}, nil
}

func bounded(value, max float64) bool {
	return value >= 0 && value <= max
}

type valhallaRoute struct {
	Trip       valhallaTrip    `json:"trip"`
	Alternates json.RawMessage `json:"alternates"`
}

type valhallaTrip struct {
	Units   string          `json:"units"`
	Summary valhallaSummary `json:"summary"`
	Legs    []struct {
		Summary   valhallaSummary `json:"summary"`
		Shape     string          `json:"shape"`
		Maneuvers []struct {
			valhallaSummary
			Instruction     string `json:"instruction"`
			BeginShapeIndex int    `json:"begin_shape_index"`
			EndShapeIndex   int    `json:"end_shape_index"`
		} `json:"maneuvers"`
	} `json:"legs"`
}

func (e *Engine) Route(ctx context.Context, input maps.RouteRequest) (maps.Route, error) {
	if err := input.Validate(); err != nil {
		return maps.Route{}, err
	}
	request := valhallaRequest{
		Locations: input.Waypoints, Costing: input.Profile, Alternates: input.Alternates,
		Units: "kilometers", ShapeFormat: "polyline6", DirectionsType: "none",
	}
	if input.IncludeDirections {
		request.DirectionsType = "instructions"
	}
	if input.DepartNow {
		request.DateTime = &struct {
			Type int `json:"type"`
		}{Type: 0}
	}
	return e.findRoute(ctx, "route", request, len(input.Waypoints)-1)
}

func (e *Engine) Match(ctx context.Context, input maps.MatchRequest) (maps.Route, error) {
	if err := input.Validate(); err != nil {
		return maps.Route{}, err
	}
	return e.findRoute(ctx, "trace_route", valhallaRequest{
		Shape: input.Trace, ShapeMatch: "map_snap", Costing: input.Profile,
		Units: "kilometers", ShapeFormat: "polyline6", DirectionsType: "none",
	}, 0)
}

func (e *Engine) findRoute(ctx context.Context, action string, request valhallaRequest, expectedLegs int) (maps.Route, error) {
	var response valhallaRoute
	if err := e.callValhalla(ctx, action, request, &response); err != nil {
		return maps.Route{}, err
	}
	result, err := convertValhallaTrip(response.Trip, expectedLegs)
	if err != nil {
		return maps.Route{}, err
	}
	// trace_route uses "alternates" for discontinuous fragments, not alternate
	// directions to the same destination. Preserve the existing match contract.
	if request.Alternates == 0 || len(response.Alternates) == 0 {
		return result, nil
	}
	var candidates []struct {
		Trip valhallaTrip `json:"trip"`
	}
	if json.Unmarshal(response.Alternates, &candidates) != nil {
		return maps.Route{}, maps.ErrUnavailable
	}
	for _, candidate := range candidates[:min(request.Alternates, len(candidates))] {
		alternate, err := convertValhallaTrip(candidate.Trip, expectedLegs)
		if err != nil {
			return maps.Route{}, err
		}
		result.Alternates = append(result.Alternates, alternate)
	}
	return result, nil
}

const (
	maxValhallaLegs      = 512
	maxValhallaManeuvers = 10000
)

func convertValhallaTrip(trip valhallaTrip, expectedLegs int) (maps.Route, error) {
	summary, err := trip.Summary.travelTime()
	if err != nil || (trip.Units != "" && trip.Units != "kilometers") || len(trip.Legs) == 0 || len(trip.Legs) > maxValhallaLegs ||
		(expectedLegs > 0 && len(trip.Legs) != expectedLegs) {
		return maps.Route{}, maps.ErrUnavailable
	}
	result := maps.Route{TravelTime: summary, Legs: make([]maps.Leg, 0, len(trip.Legs))}
	for _, leg := range trip.Legs {
		travel, err := leg.Summary.travelTime()
		if err != nil || leg.Shape == "" || len(leg.Maneuvers) > maxValhallaManeuvers {
			return maps.Route{}, maps.ErrUnavailable
		}
		// Fail closed on a shape clients cannot decode, and bound maneuver
		// indices to points that actually exist in that shape.
		shapePoints, err := maps.DecodePolyline6(leg.Shape)
		if err != nil {
			return maps.Route{}, maps.ErrUnavailable
		}
		out := maps.Leg{TravelTime: travel, Shape: leg.Shape}
		if len(leg.Maneuvers) > 0 {
			out.Maneuvers = make([]maps.Maneuver, 0, len(leg.Maneuvers))
		}
		for _, maneuver := range leg.Maneuvers {
			travel, err := maneuver.travelTime()
			if err != nil || maneuver.BeginShapeIndex < 0 || maneuver.EndShapeIndex < maneuver.BeginShapeIndex ||
				maneuver.EndShapeIndex >= len(shapePoints) {
				return maps.Route{}, maps.ErrUnavailable
			}
			out.Maneuvers = append(out.Maneuvers, maps.Maneuver{
				TravelTime: travel, Instruction: sanitizeText(maneuver.Instruction),
				BeginShapeIndex: maneuver.BeginShapeIndex, EndShapeIndex: maneuver.EndShapeIndex,
			})
		}
		result.Legs = append(result.Legs, out)
	}
	return result, nil
}

func (e *Engine) Matrix(ctx context.Context, input maps.MatrixRequest) (maps.Matrix, error) {
	if err := input.Validate(); err != nil {
		return maps.Matrix{}, err
	}
	verbose := false
	request := valhallaRequest{
		Sources: input.Sources, Targets: input.Targets, Costing: input.Profile,
		Units: "kilometers", Verbose: &verbose,
	}
	var response struct {
		Pairs struct {
			Durations [][]*float64 `json:"durations"`
			Distances [][]*float64 `json:"distances"`
		} `json:"sources_to_targets"`
	}
	if err := e.callValhalla(ctx, "sources_to_targets", request, &response); err != nil {
		return maps.Matrix{}, err
	}
	durations, distances := response.Pairs.Durations, response.Pairs.Distances
	if len(durations) != len(input.Sources) || len(distances) != len(input.Sources) {
		return maps.Matrix{}, maps.ErrUnavailable
	}
	result := maps.Matrix{Rows: make([][]*maps.TravelTime, len(input.Sources))}
	for i := range durations {
		if len(durations[i]) != len(input.Targets) || len(distances[i]) != len(input.Targets) {
			return maps.Matrix{}, maps.ErrUnavailable
		}
		result.Rows[i] = make([]*maps.TravelTime, len(input.Targets))
		for j, duration := range durations[i] {
			distance := distances[i][j]
			if duration == nil && distance == nil {
				continue
			}
			travel, err := (valhallaSummary{Time: duration, Length: distance}).travelTime()
			if err != nil {
				return maps.Matrix{}, err
			}
			result.Rows[i][j] = &travel
		}
	}
	return result, nil
}

func (e *Engine) callValhalla(ctx context.Context, action string, request valhallaRequest, output any) error {
	ctx = contextOrBackground(ctx)
	if e == nil || e.http == nil || e.valhalla == nil {
		return maps.ErrNotConfigured
	}
	if request.Costing == "" {
		request.Costing = maps.Auto
	}
	status, raw, err := httpx.Request(ctx, e.http, e.valhalla, http.MethodPost, action, "", nil, request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return maps.ErrUnavailable
	}
	if status == http.StatusOK && json.Unmarshal(raw, output) == nil {
		return nil
	}
	if status == http.StatusBadRequest {
		var problem struct {
			Code int `json:"error_code"`
		}
		if json.Unmarshal(raw, &problem) == nil {
			switch problem.Code {
			case 170, 171, 172, 440, 441, 442, 443, 444, 445:
				return maps.ErrNoResult
			case 150, 151, 152, 153, 154, 155, 156, 157, 158:
				return maps.ErrInvalidInput
			}
		}
	}
	return maps.ErrUnavailable
}
