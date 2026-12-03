package maps_test

import (
	"encoding/json"
	"errors"
	"testing"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
)

func TestSnapRequestValidate(t *testing.T) {
	for _, tc := range []struct {
		raw string
		ok  bool
	}{
		{`{"location":{"lat":0,"lon":0}}`, true},
		{`{}`, false},
		{`null`, false},
		{`{"location":null}`, false},
		{`{"location":{"lat":-1.2,"lon":36.7},"profile":"motorcycle","max_distance_meters":1000}`, true},
		{`{"location":{"lat":-1.2,"lon":36.7},"max_distance_meters":-1}`, false},
		{`{"location":{"lat":-1.2,"lon":36.7},"max_distance_meters":1001}`, false},
		{`{"location":{"lat":-1.2,"lon":36.7},"profile":"unsupported"}`, false},
		{`{"location":{"lat":-1.2}}`, false},
		{`{"location":{"lat":91,"lon":36.7}}`, false},
	} {
		var request maps.SnapRequest
		err := json.Unmarshal([]byte(tc.raw), &request)
		if err == nil {
			err = request.Validate()
		}
		if tc.ok && err != nil || !tc.ok && !errors.Is(err, maps.ErrInvalidInput) {
			t.Errorf("SnapRequest(%s): expected valid=%t, got %v", tc.raw, tc.ok, err)
		}
	}
}

func TestSnapRequestRejectsUnknownFields(t *testing.T) {
	for _, raw := range []string{
		`{"location":{"lat":0,"lon":0},"unexpected":true}`,
		`{"location":{"lat":0,"lon":0,"unexpected":true}}`,
	} {
		var request maps.SnapRequest
		if err := json.Unmarshal([]byte(raw), &request); err == nil {
			t.Errorf("expected unknown field error for %s", raw)
		}
	}
}
