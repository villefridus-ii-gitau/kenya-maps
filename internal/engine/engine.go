package engine

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/mwangigitau/kenya-maps/internal/httpx"
)

type Config struct {
	ValhallaURL      string
	PhotonURL        string
	AllowPrivateHTTP bool
	Timeout          time.Duration
}

type Engine struct {
	valhalla, photon *url.URL
	http             *http.Client
}

func New(config Config) (*Engine, error) {
	valhalla, err := httpx.Endpoint(config.ValhallaURL, config.AllowPrivateHTTP)
	if err != nil {
		return nil, errors.New("invalid Valhalla endpoint configuration")
	}
	var photon *url.URL
	if config.PhotonURL != "" {
		photon, err = httpx.Endpoint(config.PhotonURL, config.AllowPrivateHTTP)
		if err != nil {
			return nil, errors.New("invalid Photon endpoint configuration")
		}
	}
	if config.Timeout <= 0 || config.Timeout > 15*time.Second {
		return nil, errors.New("engine timeout must be positive and at most 15 seconds")
	}
	return &Engine{valhalla: valhalla, photon: photon, http: httpx.Client(config.Timeout, nil)}, nil
}

func (e *Engine) Ready(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for _, upstream := range []*url.URL{e.valhalla, e.photon} {
		if upstream == nil {
			continue
		}
		status, _, err := httpx.Request(ctx, e.http, upstream, http.MethodGet, "status", "", nil, nil)
		if err != nil || status != http.StatusOK {
			return false
		}
	}
	return true
}
