package maps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mwangigitau/kenya-maps/internal/httpx"
)

type Config struct {
	BaseURL string
	Token   string
	Timeout time.Duration
	// HTTPClient can supply a private CA or a custom transport.
	HTTPClient *http.Client
}

// Client can be shared by concurrent callers. It makes one attempt per call.
type Client struct {
	endpoint *url.URL
	token    string
	http     *http.Client
}

func NewClient(config Config) (*Client, error) {
	endpoint, err := httpx.Endpoint(config.BaseURL, false)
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

// ValidateToken accepts an opaque token composed of printable non-space ASCII.
func ValidateToken(token string) error {
	if len(token) < 32 || len(token) > 256 || strings.IndexFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	}) >= 0 {
		return errors.New("maps token must contain 32 to 256 printable non-space ASCII characters")
	}
	return nil
}

func (c *Client) Route(ctx context.Context, request RouteRequest) (Route, error) {
	if err := request.Validate(); err != nil {
		return Route{}, err
	}
	return call[Route](ctx, c, "route", request)
}

func (c *Client) Matrix(ctx context.Context, request MatrixRequest) (Matrix, error) {
	if err := request.Validate(); err != nil {
		return Matrix{}, err
	}
	return call[Matrix](ctx, c, "matrix", request)
}

func (c *Client) Match(ctx context.Context, request MatchRequest) (Route, error) {
	if err := request.Validate(); err != nil {
		return Route{}, err
	}
	return call[Route](ctx, c, "match", request)
}

func (c *Client) Search(ctx context.Context, request SearchRequest) ([]Place, error) {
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

func call[T any](ctx context.Context, c *Client, method string, request any) (T, error) {
	var zero T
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
		if json.Unmarshal(raw, &result) == nil && result != nil {
			return *result, nil
		}
		err = ErrUnavailable
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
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
