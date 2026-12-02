package maps

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultReverseRadiusMeters = 500
	MaxReverseRadiusMeters     = 50000
	maxGeocodeFieldBytes       = 128
)

// GeocodeRequest finds an address by its components rather than as search text.
type GeocodeRequest struct {
	CountryCode string       `json:"country_code,omitempty"`
	Region      string       `json:"region,omitempty"`
	County      string       `json:"county,omitempty"`
	Locality    string       `json:"locality,omitempty"`
	Postcode    string       `json:"postcode,omitempty"`
	District    string       `json:"district,omitempty"`
	HouseNumber string       `json:"house_number,omitempty"`
	Street      string       `json:"street,omitempty"`
	Lang        string       `json:"lang,omitempty"`
	Near        *Point       `json:"near,omitempty"`
	BBox        *BoundingBox `json:"bbox,omitempty"`
	Layers      []string     `json:"layers,omitempty"`
	Limit       int          `json:"limit,omitempty"`
}

func (r GeocodeRequest) Validate() error {
	if r.CountryCode != "" {
		code := r.CountryCode
		if len(code) != 2 || !asciiLetter(code[0]) || !asciiLetter(code[1]) {
			return fmt.Errorf("%w: country_code must be a 2-letter country code", ErrInvalidInput)
		}
	}
	fields := [...]string{r.Region, r.County, r.Locality, r.Postcode, r.District, r.HouseNumber, r.Street}
	nonempty := false
	for _, text := range fields {
		if len(text) > maxGeocodeFieldBytes || !utf8.ValidString(text) ||
			strings.IndexFunc(text, unicode.IsControl) >= 0 {
			return fmt.Errorf("%w: invalid address component", ErrInvalidInput)
		}
		nonempty = nonempty || strings.TrimSpace(text) != ""
	}
	if !nonempty {
		return fmt.Errorf("%w: provide at least one address component besides country_code", ErrInvalidInput)
	}
	if r.Near != nil {
		if err := r.Near.Validate(); err != nil {
			return err
		}
	}
	if r.BBox != nil {
		if err := r.BBox.Validate(); err != nil {
			return err
		}
	}
	return validateGeocodeOptions(r.Lang, r.Limit, r.Layers)
}

// ReverseSearchRequest finds nearby mapped features within a radius in metres.
// A zero radius uses DefaultReverseRadiusMeters; a zero limit uses five results.
type ReverseSearchRequest struct {
	Location     Point    `json:"location"`
	RadiusMeters int      `json:"radius_meters,omitempty"`
	Lang         string   `json:"lang,omitempty"`
	Layers       []string `json:"layers,omitempty"`
	Limit        int      `json:"limit,omitempty"`
}

// UnmarshalJSON distinguishes a missing location from the valid point (0,0).
func (r *ReverseSearchRequest) UnmarshalJSON(data []byte) error {
	type wire ReverseSearchRequest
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
	*r = ReverseSearchRequest(parsed)
	return nil
}

func (r ReverseSearchRequest) Validate() error {
	if err := r.Location.Validate(); err != nil {
		return err
	}
	if r.RadiusMeters < 0 || r.RadiusMeters > MaxReverseRadiusMeters {
		return fmt.Errorf("%w: invalid reverse-search radius", ErrInvalidInput)
	}
	return validateGeocodeOptions(r.Lang, r.Limit, r.Layers)
}

func asciiLetter(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func validateGeocodeOptions(lang string, limit int, layers []string) error {
	if lang != "" && !isValidLangCode(lang) {
		return fmt.Errorf("%w: language must be a 2-letter lowercase ISO code", ErrInvalidInput)
	}
	if limit < 0 || limit > MaxPlaces {
		return fmt.Errorf("%w: invalid result limit", ErrInvalidInput)
	}
	if len(layers) > 9 {
		return fmt.Errorf("%w: too many place layers", ErrInvalidInput)
	}
	for i, layer := range layers {
		switch layer {
		case "house", "street", "locality", "district", "city", "county", "state", "country", "other":
		default:
			return fmt.Errorf("%w: invalid place layer", ErrInvalidInput)
		}
		for _, previous := range layers[:i] {
			if previous == layer {
				return fmt.Errorf("%w: duplicate place layer", ErrInvalidInput)
			}
		}
	}
	return nil
}
