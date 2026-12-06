// Package sdk provides a thin facade mirroring the root github.com/villefridus-ii-gitau/kenya-maps
// package for consumers using the standard sdk/go import convention across Kenya services.
package sdk

import maps "github.com/villefridus-ii-gitau/kenya-maps"

type (
	Config               = maps.Config
	Client               = maps.Client
	Point                = maps.Point
	BoundingBox          = maps.BoundingBox
	Profile              = maps.Profile
	RouteRequest         = maps.RouteRequest
	TravelTime           = maps.TravelTime
	Route                = maps.Route
	Leg                  = maps.Leg
	Maneuver             = maps.Maneuver
	MatrixRequest        = maps.MatrixRequest
	Matrix               = maps.Matrix
	MatchRequest         = maps.MatchRequest
	SearchRequest        = maps.SearchRequest
	GeocodeRequest       = maps.GeocodeRequest
	ReverseSearchRequest = maps.ReverseSearchRequest
	SnapRequest          = maps.SnapRequest
	SnapResult           = maps.SnapResult
	Place                = maps.Place
)

const (
	Auto               = maps.Auto
	Motorcycle         = maps.Motorcycle
	MotorScooter       = maps.MotorScooter
	Truck              = maps.Truck
	Bicycle            = maps.Bicycle
	Pedestrian         = maps.Pedestrian
	MaxWaypoints       = maps.MaxWaypoints
	MaxRouteAlternates = maps.MaxRouteAlternates
	MaxMatrixPairs     = maps.MaxMatrixPairs
	MaxTracePoints     = maps.MaxTracePoints
	MaxPlaces          = maps.MaxPlaces
	MaxQueryBytes      = maps.MaxQueryBytes
	MaxRawQueryBytes   = maps.MaxRawQueryBytes
	MinQueryRunes      = maps.MinQueryRunes
	MinTokenLength     = maps.MinTokenLength
	MaxTokenLength     = maps.MaxTokenLength

	DefaultReverseRadiusMeters = maps.DefaultReverseRadiusMeters
	MaxReverseRadiusMeters     = maps.MaxReverseRadiusMeters
	DefaultSnapDistanceMeters  = maps.DefaultSnapDistanceMeters
	MaxSnapDistanceMeters      = maps.MaxSnapDistanceMeters
)

var (
	ErrInvalidInput  = maps.ErrInvalidInput
	ErrUnauthorized  = maps.ErrUnauthorized
	ErrNoResult      = maps.ErrNoResult
	ErrBusy          = maps.ErrBusy
	ErrUnavailable   = maps.ErrUnavailable
	ErrNotConfigured = maps.ErrNotConfigured
	KenyaBounds      = maps.KenyaBounds
)

func NewClient(config Config) (*Client, error) { return maps.NewClient(config) }
func ValidateToken(token string) error         { return maps.ValidateToken(token) }
func LoadToken(token, tokenFile string) (string, error) {
	return maps.LoadToken(token, tokenFile)
}
func NormalizeLangCode(lang string) (string, error) { return maps.NormalizeLangCode(lang) }
func HaversineMeters(a, b Point) (float64, error)   { return maps.HaversineMeters(a, b) }
func DecodePolyline6(encoded string) ([]Point, error) {
	return maps.DecodePolyline6(encoded)
}
