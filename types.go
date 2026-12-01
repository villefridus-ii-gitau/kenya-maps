// Package maps is a typed client for a self-hosted Kenya Maps service.
package maps

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidInput  = errors.New("invalid maps request")
	ErrUnauthorized  = errors.New("maps authorization failed")
	ErrNoResult      = errors.New("no map result")
	ErrBusy          = errors.New("maps service busy")
	ErrUnavailable   = errors.New("maps service unavailable")
	ErrNotConfigured = errors.New("maps capability is not configured")
)

const (
	MaxWaypoints   = 16
	MaxMatrixPairs = 100
	MaxTracePoints = 256
	MaxPlaces      = 10
)

// Point uses WGS84 decimal degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

func (p Point) Validate() error {
	if math.IsNaN(p.Lat) || math.IsNaN(p.Lon) ||
		p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
		return fmt.Errorf("%w: latitude or longitude outside its range", ErrInvalidInput)
	}
	return nil
}

func (p *Point) UnmarshalJSON(data []byte) error {
	var fields struct {
		Lat *float64 `json:"lat"`
		Lon *float64 `json:"lon"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil {
		return err
	}
	if fields.Lat == nil || fields.Lon == nil {
		return fmt.Errorf("%w: lat and lon are required", ErrInvalidInput)
	}
	point := Point{Lat: *fields.Lat, Lon: *fields.Lon}
	if err := point.Validate(); err != nil {
		return err
	}
	*p = point
	return nil
}

type Profile string

const (
	Auto         Profile = "auto"
	Motorcycle   Profile = "motorcycle"
	MotorScooter Profile = "motor_scooter"
	Truck        Profile = "truck"
	Bicycle      Profile = "bicycle"
	Pedestrian   Profile = "pedestrian"
)

func (p Profile) Validate() error {
	switch p {
	case "", Auto, Motorcycle, MotorScooter, Truck, Bicycle, Pedestrian:
		return nil
	default:
		return fmt.Errorf("%w: unsupported routing profile", ErrInvalidInput)
	}
}

type RouteRequest struct {
	Waypoints         []Point `json:"waypoints"`
	Profile           Profile `json:"profile,omitempty"`
	IncludeDirections bool    `json:"include_directions,omitempty"`
	DepartNow         bool    `json:"depart_now,omitempty"`
}

func (r RouteRequest) Validate() error {
	if err := validatePoints(r.Waypoints, 2, MaxWaypoints); err != nil {
		return err
	}
	return r.Profile.Validate()
}

type TravelTime struct {
	DistanceMeters  int64 `json:"distance_meters"`
	DurationSeconds int64 `json:"duration_seconds"`
}

type Route struct {
	TravelTime
	Legs []Leg `json:"legs"`
}

type Leg struct {
	TravelTime
	// Shape is a latitude-first encoded polyline with six decimal places.
	Shape     string     `json:"shape"`
	Maneuvers []Maneuver `json:"maneuvers,omitempty"`
}

type Maneuver struct {
	TravelTime
	Instruction     string `json:"instruction"`
	BeginShapeIndex int    `json:"begin_shape_index"`
	EndShapeIndex   int    `json:"end_shape_index"`
}

type MatrixRequest struct {
	Sources []Point `json:"sources"`
	Targets []Point `json:"targets"`
	Profile Profile `json:"profile,omitempty"`
}

func (r MatrixRequest) Validate() error {
	if len(r.Sources) == 0 || len(r.Targets) == 0 || len(r.Sources) > MaxMatrixPairs/len(r.Targets) {
		return fmt.Errorf("%w: matrix must contain 1 to %d source-target pairs", ErrInvalidInput, MaxMatrixPairs)
	}
	if err := validatePoints(r.Sources, 1, MaxMatrixPairs); err != nil {
		return err
	}
	if err := validatePoints(r.Targets, 1, MaxMatrixPairs); err != nil {
		return err
	}
	return r.Profile.Validate()
}

// Matrix is ordered by source, then by target. A nil cell is unreachable.
type Matrix struct {
	Rows [][]*TravelTime `json:"rows"`
}

type MatchRequest struct {
	Trace   []Point `json:"trace"`
	Profile Profile `json:"profile,omitempty"`
}

func (r MatchRequest) Validate() error {
	if err := validatePoints(r.Trace, 2, MaxTracePoints); err != nil {
		return err
	}
	return r.Profile.Validate()
}

type SearchRequest struct {
	Query string `json:"query"`
	Near  *Point `json:"near,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

func (r SearchRequest) Validate() error {
	q := strings.TrimSpace(r.Query)
	if len(q) > 480 || !utf8.ValidString(q) || utf8.RuneCountInString(q) < 2 ||
		strings.IndexFunc(r.Query, unicode.IsControl) >= 0 || r.Limit < 0 || r.Limit > MaxPlaces {
		return fmt.Errorf("%w: invalid search text or limit", ErrInvalidInput)
	}
	if r.Near != nil {
		return r.Near.Validate()
	}
	return nil
}

type Place struct {
	Location    Point  `json:"location"`
	Name        string `json:"name"`
	Street      string `json:"street,omitempty"`
	HouseNumber string `json:"house_number,omitempty"`
	Locality    string `json:"locality,omitempty"`
	Region      string `json:"region,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	OSMType     string `json:"osm_type,omitempty"`
	OSMID       int64  `json:"osm_id,omitempty"`
}

func validatePoints(points []Point, minCount, maxCount int) error {
	if len(points) < minCount || len(points) > maxCount {
		return fmt.Errorf("%w: expected %d to %d coordinates", ErrInvalidInput, minCount, maxCount)
	}
	for i, point := range points {
		if err := point.Validate(); err != nil {
			return fmt.Errorf("point %d: %w", i, err)
		}
	}
	return nil
}
