package engine

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	maps "github.com/villefridus-ii-gitau/kenya-maps"
	"github.com/villefridus-ii-gitau/kenya-maps/internal/httpx"
)

func (e *Engine) Search(ctx context.Context, input maps.SearchRequest) ([]maps.Place, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	limit := input.Limit
	if limit == 0 {
		limit = 5
	}
	query := url.Values{"q": {strings.TrimSpace(input.Query)}, "limit": {strconv.Itoa(limit)}}
	if input.Near != nil {
		setPoint(query, *input.Near)
	}
	if input.BBox != nil {
		query.Set("bbox", formatBBox(*input.BBox))
	}
	if input.Lang != "" {
		query.Set("lang", input.Lang)
	}
	return e.places(ctx, "api", query, limit, false)
}

// Geocode sends address components to Photon's structured forward geocoder.
func (e *Engine) Geocode(ctx context.Context, input maps.GeocodeRequest) ([]maps.Place, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	limit := input.Limit
	if limit == 0 {
		limit = 5
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	fields := [...]struct{ key, text string }{
		{"countrycode", strings.ToUpper(input.CountryCode)},
		{"state", input.Region}, {"county", input.County}, {"city", input.Locality},
		{"postcode", input.Postcode}, {"district", input.District},
		{"housenumber", input.HouseNumber}, {"street", input.Street},
	}
	for _, field := range fields {
		if raw := strings.TrimSpace(field.text); raw != "" {
			query.Set(field.key, raw)
		}
	}
	if input.Near != nil {
		setPrecisePoint(query, *input.Near)
	}
	if b := input.BBox; b != nil {
		query.Set("bbox", strings.Join([]string{
			decimal(b.MinLon), decimal(b.MinLat), decimal(b.MaxLon), decimal(b.MaxLat),
		}, ","))
	}
	setPlaceOptions(query, input.Lang, input.Layers)
	return e.places(ctx, "structured", query, limit, true)
}

// ReverseSearch returns mapped feature points within the requested radius, not road access points.
func (e *Engine) ReverseSearch(ctx context.Context, input maps.ReverseSearchRequest) ([]maps.Place, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	limit, radius := input.Limit, input.RadiusMeters
	if limit == 0 {
		limit = 5
	}
	if radius == 0 {
		radius = maps.DefaultReverseRadiusMeters
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}, "radius": {decimal(float64(radius) / 1000)}}
	setPrecisePoint(query, input.Location)
	setPlaceOptions(query, input.Lang, input.Layers)
	results, err := e.places(ctx, "reverse", query, limit, true)
	if err != nil {
		return nil, err
	}
	passed := results[:0]
	for _, place := range results {
		distance, err := maps.HaversineMeters(input.Location, place.Location)
		if err != nil || distance > float64(radius) {
			continue
		}
		meters := int(math.Round(distance))
		place.DistanceMeters = &meters
		passed = append(passed, place)
	}
	return passed, nil
}

func setPlaceOptions(query url.Values, lang string, layers []string) {
	if lang != "" {
		query.Set("lang", lang)
	}
	for _, layer := range layers {
		query.Add("layer", layer)
	}
}

func setPrecisePoint(query url.Values, point maps.Point) {
	query.Set("lat", decimal(point.Lat))
	query.Set("lon", decimal(point.Lon))
}

func decimal(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func (e *Engine) Reverse(ctx context.Context, point maps.Point) (maps.Place, error) {
	if err := point.Validate(); err != nil {
		return maps.Place{}, err
	}
	query := url.Values{"limit": {"1"}}
	setPoint(query, point)
	results, err := e.places(ctx, "reverse", query, 1, false)
	if err != nil {
		return maps.Place{}, err
	}
	if len(results) == 0 {
		return maps.Place{}, maps.ErrNoResult
	}
	return results[0], nil
}

func setPoint(query url.Values, point maps.Point) {
	query.Set("lat", strconv.FormatFloat(point.Lat, 'f', 6, 64))
	query.Set("lon", strconv.FormatFloat(point.Lon, 'f', 6, 64))
}

func formatBBox(b maps.BoundingBox) string {
	return strconv.FormatFloat(b.MinLon, 'f', 6, 64) + "," +
		strconv.FormatFloat(b.MinLat, 'f', 6, 64) + "," +
		strconv.FormatFloat(b.MaxLon, 'f', 6, 64) + "," +
		strconv.FormatFloat(b.MaxLat, 'f', 6, 64)
}

func (e *Engine) places(ctx context.Context, action string, query url.Values, limit int, includeOSMTags bool) ([]maps.Place, error) {
	ctx = contextOrBackground(ctx)
	if e == nil || e.http == nil || e.photon == nil {
		return nil, maps.ErrNotConfigured
	}
	status, raw, err := httpx.Request(ctx, e.http, e.photon, http.MethodGet, action, "", query, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, maps.ErrUnavailable
	}
	if status != http.StatusOK {
		return nil, maps.ErrUnavailable
	}
	var response struct {
		Features []struct {
			Geometry struct {
				Type        string     `json:"type"`
				Coordinates []*float64 `json:"coordinates"`
			} `json:"geometry"`
			Properties struct {
				Name        string `json:"name"`
				Street      string `json:"street"`
				HouseNumber string `json:"housenumber"`
				City        string `json:"city"`
				District    string `json:"district"`
				County      string `json:"county"`
				Region      string `json:"state"`
				Postcode    string `json:"postcode"`
				CountryCode string `json:"countrycode"`
				OSMType     string `json:"osm_type"`
				OSMKey      string `json:"osm_key"`
				OSMValue    string `json:"osm_value"`
				OSMID       int64  `json:"osm_id"`
			} `json:"properties"`
		} `json:"features"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Features == nil {
		return nil, maps.ErrUnavailable
	}
	results := make([]maps.Place, 0, min(limit, len(response.Features)))
	for _, feature := range response.Features {
		coords := feature.Geometry.Coordinates
		if feature.Geometry.Type != "Point" || len(coords) < 2 || coords[0] == nil || coords[1] == nil {
			continue
		}
		point := maps.Point{Lon: *coords[0], Lat: *coords[1]}
		if point.Validate() != nil {
			continue
		}
		p := feature.Properties
		street := sanitizeText(p.Street)
		house := sanitizeText(p.HouseNumber)
		city := sanitizeText(p.City)
		district := sanitizeText(p.District)
		county := sanitizeText(p.County)
		region := sanitizeText(p.Region)
		postcode := sanitizeText(p.Postcode)
		countryCode := strings.ToUpper(sanitizeText(p.CountryCode))
		if len(countryCode) != 2 || !asciiLetter(countryCode[0]) || !asciiLetter(countryCode[1]) {
			countryCode = ""
		}
		osmType := sanitizeText(p.OSMType)
		osmID := p.OSMID
		if osmID < 0 {
			osmID = 0
		}

		locality := city
		if locality == "" {
			locality = district
		}
		if locality == "" {
			locality = county
		}
		name := sanitizeText(p.Name)
		if name == "" {
			name = strings.TrimSpace(street + " " + house)
		}
		if name == "" {
			name = locality
		}
		if name == "" {
			name = region
		}
		if name == "" {
			continue
		}
		place := maps.Place{
			Location:    point,
			Name:        name,
			Street:      street,
			HouseNumber: house,
			Locality:    locality,
			County:      county,
			Region:      region,
			Postcode:    postcode,
			CountryCode: countryCode,
			OSMType:     osmType,
			OSMID:       osmID,
		}
		if includeOSMTags {
			place.OSMKey = sanitizeText(p.OSMKey)
			place.OSMValue = sanitizeText(p.OSMValue)
		}
		results = append(results, place)
		if len(results) == limit {
			break
		}
	}
	return results, nil
}

const maxSanitizedTextRunes = 512

func sanitizeText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		s = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, s))
	}
	// Bound upstream-controlled text so a compromised/misbehaving provider
	// cannot amplify a 2 MiB response into unbounded client-facing strings.
	if len(s) > maxSanitizedTextRunes {
		runes := []rune(s)
		if len(runes) > maxSanitizedTextRunes {
			s = string(runes[:maxSanitizedTextRunes])
		}
	}
	return s
}

func asciiLetter(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}
