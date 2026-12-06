// Package maps is a typed, dependency-free Go client for a self-hosted Kenya Maps service.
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
	MaxWaypoints       = 16
	MaxRouteAlternates = 2
	MaxMatrixPairs     = 100
	MaxTracePoints     = 256
	MaxPlaces          = 10
	MaxQueryBytes      = 480
	MaxRawQueryBytes   = 512
	MinQueryRunes      = 2
	MinTokenLength     = 32
	MaxTokenLength     = 256
	maxPolylinePoints  = 200_000
	earthRadiusMeters  = 6_371_000.0
)

// KenyaBounds is the approximate WGS84 bounding box covering Kenya.
var KenyaBounds = BoundingBox{
	MinLon: 33.90,
	MinLat: -4.72,
	MaxLon: 41.91,
	MaxLat: 5.51,
}

// Point uses WGS84 decimal degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

func (p Point) Validate() error {
	if !(p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180) {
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

// BoundingBox constrains a geographic search in WGS84 degrees.
type BoundingBox struct {
	MinLon float64 `json:"min_lon"`
	MinLat float64 `json:"min_lat"`
	MaxLon float64 `json:"max_lon"`
	MaxLat float64 `json:"max_lat"`
}

func (b BoundingBox) Validate() error {
	if !(b.MinLat >= -90 && b.MinLat <= 90 && b.MaxLat >= -90 && b.MaxLat <= 90 &&
		b.MinLon >= -180 && b.MinLon <= 180 && b.MaxLon >= -180 && b.MaxLon <= 180) {
		return fmt.Errorf("%w: bounding box coordinates outside WGS84 range", ErrInvalidInput)
	}
	if b.MinLat >= b.MaxLat || b.MinLon >= b.MaxLon {
		return fmt.Errorf("%w: bounding box min must be strictly less than max", ErrInvalidInput)
	}
	return nil
}

func (b *BoundingBox) UnmarshalJSON(data []byte) error {
	var fields struct {
		MinLon *float64 `json:"min_lon"`
		MinLat *float64 `json:"min_lat"`
		MaxLon *float64 `json:"max_lon"`
		MaxLat *float64 `json:"max_lat"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil {
		return err
	}
	if fields.MinLon == nil || fields.MinLat == nil || fields.MaxLon == nil || fields.MaxLat == nil {
		return fmt.Errorf("%w: bounding box requires min_lon, min_lat, max_lon, and max_lat", ErrInvalidInput)
	}
	box := BoundingBox{
		MinLon: *fields.MinLon,
		MinLat: *fields.MinLat,
		MaxLon: *fields.MaxLon,
		MaxLat: *fields.MaxLat,
	}
	if err := box.Validate(); err != nil {
		return err
	}
	*b = box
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
		return fmt.Errorf("%w: unsupported routing profile (valid profiles: auto, motorcycle, motor_scooter, truck, bicycle, pedestrian)", ErrInvalidInput)
	}
}

// Normalize maps forgiving spellings of a routing profile to its canonical
// wire value: surrounding whitespace and case are ignored, separators are
// unified ("motor-scooter" == "motor_scooter"), and common synonyms are
// accepted ("car"/"driving" -> auto, "motorbike" -> motorcycle, "scooter" ->
// motor_scooter, "lorry" -> truck, "bike"/"cycling" -> bicycle,
// "walk"/"walking"/"foot" -> pedestrian). The empty profile (the server
// default) normalizes to itself. Client methods apply Normalize
// automatically; Validate and the HTTP wire format remain canonical-only.
func (p Profile) Normalize() (Profile, error) {
	s := strings.ToLower(strings.TrimSpace(string(p)))
	s = strings.ReplaceAll(s, "-", "_")
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}
	if s == "" {
		return "", nil
	}
	switch Profile(s) {
	case Auto, Motorcycle, MotorScooter, Truck, Bicycle, Pedestrian:
		return Profile(s), nil
	}
	switch s {
	case "car", "automobile", "driving", "drive", "vehicle":
		return Auto, nil
	case "motorbike", "motor_bike", "motor_cycle":
		return Motorcycle, nil
	case "scooter", "moped", "motorscooter":
		return MotorScooter, nil
	case "lorry", "hgv":
		return Truck, nil
	case "bike", "cycle", "cycling":
		return Bicycle, nil
	case "walk", "walking", "foot", "on_foot":
		return Pedestrian, nil
	}
	display := s
	if len(display) > 32 {
		display = display[:32] + "..."
	}
	return "", fmt.Errorf("%w: unsupported routing profile %q (valid profiles: auto, motorcycle, motor_scooter, truck, bicycle, pedestrian)", ErrInvalidInput, display)
}

// NormalizeLangCode maps forgiving language spellings to a 2-letter lowercase
// ISO code: surrounding whitespace and case are ignored and a locale suffix
// is dropped ("EN" -> "en", "en-US"/"en_US" -> "en"). The empty value (the
// server default) normalizes to itself. Client methods apply it
// automatically; Validate and the HTTP wire format remain strict.
func NormalizeLangCode(lang string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(lang))
	if idx := strings.IndexFunc(s, func(r rune) bool { return r == '-' || r == '_' }); idx >= 0 {
		s = s[:idx]
	}
	if s == "" {
		return "", nil
	}
	if !isValidLangCode(s) {
		return "", fmt.Errorf("%w: language must be a 2-letter lowercase ISO code (or a locale such as en-US)", ErrInvalidInput)
	}
	return s, nil
}

func normalizeLayers(layers []string) ([]string, error) {
	if layers == nil {
		return nil, nil
	}
	normalized := make([]string, len(layers))
	for i, layer := range layers {
		normalized[i] = strings.ToLower(strings.TrimSpace(layer))
	}
	return normalized, nil
}

type RouteRequest struct {
	Waypoints         []Point `json:"waypoints"`
	Profile           Profile `json:"profile,omitempty"`
	IncludeDirections bool    `json:"include_directions,omitempty"`
	DepartNow         bool    `json:"depart_now,omitempty"`
	// Alternates requests up to two additional static point-to-point routes.
	Alternates int `json:"alternates,omitempty"`
}

func (r RouteRequest) Validate() error {
	if err := validatePoints(r.Waypoints, 2, MaxWaypoints); err != nil {
		return err
	}
	if r.Alternates < 0 || r.Alternates > MaxRouteAlternates || (r.Alternates > 0 && (len(r.Waypoints) != 2 || r.DepartNow)) {
		return fmt.Errorf("%w: alternatives require two waypoints, static costing, and a count from 0 to %d", ErrInvalidInput, MaxRouteAlternates)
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
	// Alternates excludes the best route and is omitted if none were found.
	Alternates []Route `json:"alternates,omitempty"`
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
	Query string       `json:"query"`
	Near  *Point       `json:"near,omitempty"`
	BBox  *BoundingBox `json:"bbox,omitempty"`
	Lang  string       `json:"lang,omitempty"`
	Limit int          `json:"limit,omitempty"`
}

func (r SearchRequest) Validate() error {
	if len(r.Query) > MaxRawQueryBytes || !utf8.ValidString(r.Query) ||
		strings.IndexFunc(r.Query, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: invalid search text", ErrInvalidInput)
	}
	q := strings.TrimSpace(r.Query)
	if len(q) > MaxQueryBytes || utf8.RuneCountInString(q) < MinQueryRunes || r.Limit < 0 || r.Limit > MaxPlaces {
		return fmt.Errorf("%w: invalid search text or limit", ErrInvalidInput)
	}
	if r.Lang != "" && !isValidLangCode(r.Lang) {
		return fmt.Errorf("%w: language must be a 2-letter lowercase ISO code", ErrInvalidInput)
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
	return nil
}

func isValidLangCode(lang string) bool {
	return len(lang) == 2 && lang[0] >= 'a' && lang[0] <= 'z' && lang[1] >= 'a' && lang[1] <= 'z'
}

type Place struct {
	Location       Point  `json:"location"`
	Name           string `json:"name"`
	Street         string `json:"street,omitempty"`
	HouseNumber    string `json:"house_number,omitempty"`
	Locality       string `json:"locality,omitempty"`
	County         string `json:"county,omitempty"`
	Region         string `json:"region,omitempty"`
	Postcode       string `json:"postcode,omitempty"`
	CountryCode    string `json:"country_code,omitempty"`
	OSMType        string `json:"osm_type,omitempty"`
	OSMID          int64  `json:"osm_id,omitempty"`
	OSMKey         string `json:"osm_key,omitempty"`
	OSMValue       string `json:"osm_value,omitempty"`
	DistanceMeters *int   `json:"distance_meters,omitempty"`
}

// HaversineMeters returns the great-circle distance in metres between two WGS84 points.
func HaversineMeters(a, b Point) (float64, error) {
	if err := a.Validate(); err != nil {
		return 0, err
	}
	if err := b.Validate(); err != nil {
		return 0, err
	}
	const toRad = math.Pi / 180.0
	dLat := (b.Lat - a.Lat) * toRad
	dLon := (b.Lon - a.Lon) * toRad
	sinLat := math.Sin(dLat / 2)
	sinLon := math.Sin(dLon / 2)
	h := sinLat*sinLat + math.Cos(a.Lat*toRad)*math.Cos(b.Lat*toRad)*sinLon*sinLon
	if h > 1 {
		h = 1
	} else if h < 0 {
		h = 0
	}
	return 2 * earthRadiusMeters * math.Atan2(math.Sqrt(h), math.Sqrt(1-h)), nil
}

// DecodePolyline6 decodes a latitude-first encoded polyline with 1e-6 degree precision
// (as returned in Leg.Shape by Valhalla).
func DecodePolyline6(encoded string) ([]Point, error) {
	if encoded == "" {
		return nil, fmt.Errorf("%w: empty polyline", ErrInvalidInput)
	}
	points := make([]Point, 0, min(len(encoded)/4+1, 256))
	var lat, lon int64
	i := 0
	for i < len(encoded) {
		if len(points) >= maxPolylinePoints {
			return nil, fmt.Errorf("%w: polyline exceeds maximum point count", ErrInvalidInput)
		}
		dLat, next, err := decodeSignedVarint(encoded, i)
		if err != nil {
			return nil, err
		}
		dLon, next, err := decodeSignedVarint(encoded, next)
		if err != nil {
			return nil, err
		}
		i = next
		lat += dLat
		lon += dLon
		p := Point{Lat: float64(lat) / 1e6, Lon: float64(lon) / 1e6}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, nil
}

func decodeSignedVarint(s string, start int) (int64, int, error) {
	var result uint64
	var shift uint
	i := start
	for i < len(s) {
		if shift >= 60 {
			return 0, i, fmt.Errorf("%w: polyline varint overflow", ErrInvalidInput)
		}
		c := int(s[i]) - 63
		if c < 0 || c > 0x3f {
			return 0, i, fmt.Errorf("%w: invalid polyline character", ErrInvalidInput)
		}
		i++
		result |= uint64(c&0x1f) << shift
		shift += 5
		if c < 0x20 {
			if result&1 != 0 {
				return -int64((result >> 1) + 1), i, nil
			}
			return int64(result >> 1), i, nil
		}
	}
	return 0, i, fmt.Errorf("%w: truncated polyline", ErrInvalidInput)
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
