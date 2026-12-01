package engine

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	maps "github.com/mwangigitau/kenya-maps"
	"github.com/mwangigitau/kenya-maps/internal/httpx"
)

func (e *Engine) Search(ctx context.Context, input maps.SearchRequest) ([]maps.Place, error) {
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
	return e.places(ctx, "api", query, limit)
}

func (e *Engine) Reverse(ctx context.Context, point maps.Point) (maps.Place, error) {
	query := url.Values{"limit": {"1"}}
	setPoint(query, point)
	results, err := e.places(ctx, "reverse", query, 1)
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

func (e *Engine) places(ctx context.Context, action string, query url.Values, limit int) ([]maps.Place, error) {
	if e.photon == nil {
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
		osmType := sanitizeText(p.OSMType)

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
		results = append(results, maps.Place{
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
			OSMID:       p.OSMID,
		})
		if len(results) == limit {
			break
		}
	}
	return results, nil
}

func sanitizeText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.IndexFunc(s, unicode.IsControl) < 0 {
		return s
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}
