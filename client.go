package maps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-maps/internal/httpx"
)

type Config struct {
	BaseURL string
	Token   string
	Timeout time.Duration
	// AllowPrivateHTTP permits plaintext http:// only for validated private or
	// internal network hosts (RFC 1918, link-local, single-label service names,
	// or .internal/.local/.cluster.local). Loopback http:// is always allowed.
	AllowPrivateHTTP bool
	// HTTPClient can supply a private CA or a custom transport.
	// Redirects and cookie storage are always disabled on the cloned client.
	HTTPClient *http.Client
}

// Client can be shared by concurrent callers. It makes one attempt per call.
// A nil context passed to any method is treated as context.Background()
// rather than causing a panic.
type Client struct {
	endpoint *url.URL
	token    string
	http     *http.Client
}

func NewClient(config Config) (*Client, error) {
	endpoint, err := httpx.Endpoint(config.BaseURL, config.AllowPrivateHTTP)
	if err != nil {
		return nil, err
	}
	if err := ValidateToken(config.Token); err != nil {
		return nil, err
	}
	if config.Timeout == 0 {
		config.Timeout = 2 * time.Second
	}
	if config.Timeout < 0 || config.Timeout > 30*time.Second {
		return nil, errors.New("maps timeout must be 0 to 30 seconds")
	}
	return &Client{
		endpoint: endpoint,
		token:    config.Token,
		http:     httpx.Client(config.Timeout, config.HTTPClient),
	}, nil
}

// ValidateToken accepts an opaque token composed of 32 to 256 printable non-space ASCII bytes.
// It is intentionally strict: remove surrounding whitespace or a trailing newline
// (LoadToken does this for file and literal sources) before validating.
func ValidateToken(token string) error {
	if len(token) < MinTokenLength || len(token) > MaxTokenLength || strings.IndexFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	}) >= 0 {
		return errors.New("maps token must contain 32 to 256 printable non-space ASCII characters (trim surrounding whitespace and newlines)")
	}
	return nil
}

// LoadToken resolves a validated bearer token from either a literal value or a regular file.
// Setting both sources returns an error to avoid ambiguous secret precedence.
func LoadToken(token, tokenFile string) (string, error) {
	if tokenFile != "" {
		if token != "" {
			return "", errors.New("configure one maps token source")
		}
		file, err := os.Open(tokenFile)
		if err != nil {
			return "", errors.New("cannot open maps token file")
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return "", errors.New("maps token file must be a regular file")
		}
		raw, err := io.ReadAll(io.LimitReader(file, MaxTokenLength+16))
		if err != nil || len(raw) > MaxTokenLength+8 {
			return "", errors.New("cannot read maps token file")
		}
		// Tolerate a UTF-8 BOM (common when the secret file was created on
		// Windows) and trailing whitespace/newlines left by text editors.
		token = strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	} else {
		token = strings.TrimSpace(strings.TrimPrefix(token, "\ufeff"))
	}
	if err := ValidateToken(token); err != nil {
		return "", err
	}
	return token, nil
}

// CloseIdleConnections releases idle keep-alive sockets held by the underlying HTTP transport.
func (c *Client) CloseIdleConnections() {
	if c != nil && c.http != nil {
		c.http.CloseIdleConnections()
	}
}

// Health checks GET /healthz and returns nil when the service responds with HTTP 204.
func (c *Client) Health(ctx context.Context) error {
	return c.probe(ctx, "healthz")
}

// Ready checks GET /readyz and returns nil when Valhalla (and Photon if configured) are ready.
func (c *Client) Ready(ctx context.Context) error {
	return c.probe(ctx, "readyz")
}

// contextOrBackground treats a nil context as context.Background() so a
// common caller mistake fails as an ordinary (time-bounded) request instead
// of panicking inside net/http.
func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (c *Client) probe(ctx context.Context, path string) error {
	ctx = contextOrBackground(ctx)
	if c == nil || c.http == nil || c.endpoint == nil {
		return ErrNotConfigured
	}
	status, _, err := httpx.Request(ctx, c.http, c.endpoint, http.MethodGet, path, "", nil, nil)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if status == http.StatusNoContent {
		return nil
	}
	return fmt.Errorf("%w (HTTP %d)", ErrUnavailable, status)
}

func normalizeProfile(profile Profile) (Profile, error) {
	return profile.Normalize()
}

func (c *Client) Route(ctx context.Context, request RouteRequest) (Route, error) {
	profile, err := normalizeProfile(request.Profile)
	if err != nil {
		return Route{}, err
	}
	request.Profile = profile
	if err := request.Validate(); err != nil {
		return Route{}, err
	}
	return call[Route](ctx, c, "route", request)
}

func (c *Client) Matrix(ctx context.Context, request MatrixRequest) (Matrix, error) {
	profile, err := normalizeProfile(request.Profile)
	if err != nil {
		return Matrix{}, err
	}
	request.Profile = profile
	if err := request.Validate(); err != nil {
		return Matrix{}, err
	}
	return call[Matrix](ctx, c, "matrix", request)
}

func (c *Client) Match(ctx context.Context, request MatchRequest) (Route, error) {
	profile, err := normalizeProfile(request.Profile)
	if err != nil {
		return Route{}, err
	}
	request.Profile = profile
	if err := request.Validate(); err != nil {
		return Route{}, err
	}
	return call[Route](ctx, c, "match", request)
}

func (c *Client) Search(ctx context.Context, request SearchRequest) ([]Place, error) {
	lang, err := NormalizeLangCode(request.Lang)
	if err != nil {
		return nil, err
	}
	request.Lang = lang
	if err := request.Validate(); err != nil {
		return nil, err
	}
	return call[[]Place](ctx, c, "search", request)
}

func (c *Client) Reverse(ctx context.Context, location Point) (Place, error) {
	if err := location.Validate(); err != nil {
		return Place{}, err
	}
	return call[Place](ctx, c, "reverse", location)
}

// Geocode searches indexed addresses by their structured components.
func (c *Client) Geocode(ctx context.Context, request GeocodeRequest) ([]Place, error) {
	lang, err := NormalizeLangCode(request.Lang)
	if err != nil {
		return nil, err
	}
	request.Lang = lang
	request.CountryCode = strings.ToUpper(strings.TrimSpace(request.CountryCode))
	layers, err := normalizeLayers(request.Layers)
	if err != nil {
		return nil, err
	}
	request.Layers = layers
	if err := request.Validate(); err != nil {
		return nil, err
	}
	return call[[]Place](ctx, c, "geocode", request)
}

// ReverseSearch returns indexed places within a radius, with straight-line distances.
func (c *Client) ReverseSearch(ctx context.Context, request ReverseSearchRequest) ([]Place, error) {
	lang, err := NormalizeLangCode(request.Lang)
	if err != nil {
		return nil, err
	}
	request.Lang = lang
	layers, err := normalizeLayers(request.Layers)
	if err != nil {
		return nil, err
	}
	request.Layers = layers
	if err := request.Validate(); err != nil {
		return nil, err
	}
	return call[[]Place](ctx, c, "reverse-search", request)
}

// Snap finds a nearby road candidate for the selected travel profile.
func (c *Client) Snap(ctx context.Context, request SnapRequest) (SnapResult, error) {
	profile, err := normalizeProfile(request.Profile)
	if err != nil {
		return SnapResult{}, err
	}
	request.Profile = profile
	if err := request.Validate(); err != nil {
		return SnapResult{}, err
	}
	return call[SnapResult](ctx, c, "snap", request)
}

func call[T any](ctx context.Context, c *Client, method string, request any) (T, error) {
	ctx = contextOrBackground(ctx)
	var zero T
	if c == nil || c.http == nil || c.endpoint == nil {
		return zero, ErrNotConfigured
	}
	var result *T
	status, raw, err := httpx.Request(ctx, c.http, c.endpoint, http.MethodPost, "v1/"+method, c.token, nil, request)
	if err != nil {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	switch status {
	case http.StatusOK:
		if json.Unmarshal(raw, &result) == nil && result != nil && validResult(result) {
			return *result, nil
		}
		err = ErrUnavailable
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		err = ErrInvalidInput
	case http.StatusUnauthorized, http.StatusForbidden:
		err = ErrUnauthorized
	case http.StatusNotFound:
		err = ErrUnavailable
		var problem struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(raw, &problem) == nil && problem.Code == "no_result" {
			err = ErrNoResult
		}
	case http.StatusTooManyRequests:
		err = ErrBusy
	case http.StatusNotImplemented:
		err = ErrNotConfigured
	default:
		err = ErrUnavailable
	}
	return zero, fmt.Errorf("%w (HTTP %d)", err, status)
}

// validResult rejects structurally impossible success payloads (for example a
// misconfigured proxy or hand-written stub returning `{}` for a route) so
// callers get ErrUnavailable instead of a silently empty zero value.
func validResult[T any](result *T) bool {
	switch v := any(result).(type) {
	case *Route:
		if len(v.Legs) == 0 || v.DistanceMeters < 0 || v.DurationSeconds < 0 {
			return false
		}
		for _, leg := range v.Legs {
			if leg.Shape == "" || leg.DistanceMeters < 0 || leg.DurationSeconds < 0 {
				return false
			}
			for _, maneuver := range leg.Maneuvers {
				if maneuver.DistanceMeters < 0 || maneuver.DurationSeconds < 0 ||
					maneuver.BeginShapeIndex < 0 || maneuver.EndShapeIndex < maneuver.BeginShapeIndex {
					return false
				}
			}
		}
		for _, alternate := range v.Alternates {
			if !validResult(&alternate) {
				return false
			}
		}
		return true
	case *Matrix:
		if v.Rows == nil {
			return false
		}
		for _, row := range v.Rows {
			if row == nil {
				return false
			}
			for _, cell := range row {
				if cell != nil && (cell.DistanceMeters < 0 || cell.DurationSeconds < 0) {
					return false
				}
			}
		}
		return true
	case *Place:
		return v.Location.Validate() == nil
	case *[]Place:
		for _, place := range *v {
			if place.Location.Validate() != nil {
				return false
			}
		}
		return true
	case *SnapResult:
		return v.Location.Validate() == nil && v.DistanceMeters >= 0 && v.OSMWayID >= 0
	default:
		return true
	}
}
