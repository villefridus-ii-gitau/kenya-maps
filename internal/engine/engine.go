package engine

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-maps/internal/httpx"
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

func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Ready probes Valhalla (and Photon when configured) concurrently within a 1s budget.
func (e *Engine) Ready(ctx context.Context) bool {
	ctx = contextOrBackground(ctx)
	if e == nil || e.valhalla == nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	if e.photon == nil {
		return e.probeStatus(probeCtx, e.valhalla)
	}

	var (
		wg         sync.WaitGroup
		valhallaOK bool
		photonOK   bool
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		valhallaOK = e.probeStatus(probeCtx, e.valhalla)
	}()
	go func() {
		defer wg.Done()
		photonOK = e.probeStatus(probeCtx, e.photon)
	}()
	wg.Wait()
	return valhallaOK && photonOK
}

func (e *Engine) probeStatus(ctx context.Context, upstream *url.URL) bool {
	status, _, err := httpx.Request(ctx, e.http, upstream, http.MethodGet, "status", "", nil, nil)
	return err == nil && status == http.StatusOK
}
