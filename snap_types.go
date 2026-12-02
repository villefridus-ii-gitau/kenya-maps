package maps

import (
	"bytes"
	"encoding/json"
	"fmt"
)

const (
	// DefaultSnapDistanceMeters rejects road candidates beyond 100 metres by default.
	DefaultSnapDistanceMeters = 100
	// MaxSnapDistanceMeters is the largest caller-configurable snap tolerance.
	MaxSnapDistanceMeters = 1000
)

// SnapRequest locates a candidate road edge for a routing profile.
type SnapRequest struct {
	Location          Point   `json:"location"`
	Profile           Profile `json:"profile,omitempty"`
	MaxDistanceMeters int     `json:"max_distance_meters,omitempty"`
}

// UnmarshalJSON distinguishes missing coordinates from a valid point at (0,0).
func (r *SnapRequest) UnmarshalJSON(data []byte) error {
	type wire SnapRequest
	var parsed wire
	payload := struct {
		*wire
		Location *Point `json:"location"`
	}{wire: &parsed}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return err
	}
	if payload.Location == nil {
		return fmt.Errorf("%w: location is required", ErrInvalidInput)
	}
	parsed.Location = *payload.Location
	*r = SnapRequest(parsed)
	return nil
}

func (r SnapRequest) Validate() error {
	if err := r.Location.Validate(); err != nil {
		return err
	}
	if r.MaxDistanceMeters < 0 || r.MaxDistanceMeters > MaxSnapDistanceMeters {
		return fmt.Errorf("%w: snap distance must be between 0 and %d metres", ErrInvalidInput, MaxSnapDistanceMeters)
	}
	return r.Profile.Validate()
}

// SnapResult describes a geometric road correlation, not a verified pickup entrance
// or a guarantee that stopping is legal. SideOfStreet refers to the matched edge direction.
type SnapResult struct {
	Location       Point  `json:"location"`
	DistanceMeters int64  `json:"distance_meters"`
	OSMWayID       int64  `json:"osm_way_id,omitempty"`
	SideOfStreet   string `json:"side_of_street,omitempty"`
}
