package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	maps "github.com/mwangigitau/kenya-maps"
)

type Backend interface {
	Route(context.Context, maps.RouteRequest) (maps.Route, error)
	Matrix(context.Context, maps.MatrixRequest) (maps.Matrix, error)
	Match(context.Context, maps.MatchRequest) (maps.Route, error)
	Search(context.Context, maps.SearchRequest) ([]maps.Place, error)
	Reverse(context.Context, maps.Point) (maps.Place, error)
	Ready(context.Context) bool
}

const maxRequestBytes = 32 << 10

func New(backend Backend, token string, concurrency int) (http.Handler, error) {
	if err := maps.ValidateToken(token); err != nil {
		return nil, err
	}
	if backend == nil || concurrency < 1 || concurrency > 64 {
		return nil, errors.New("maps backend and a concurrency limit from 1 to 64 are required")
	}
	tokenHash := sha256.Sum256([]byte("Bearer " + token))
	slots := make(chan struct{}, concurrency)
	private := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			value := sha256.Sum256([]byte(r.Header.Get("Authorization")))
			if subtle.ConstantTimeCompare(tokenHash[:], value[:]) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				problem(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				w.Header().Set("Retry-After", "1")
				problem(w, http.StatusTooManyRequests, "busy")
				return
			}
			handler(w, r)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !backend.Ready(r.Context()) {
			problem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/route", private(endpoint(backend.Route)))
	mux.HandleFunc("POST /v1/matrix", private(endpoint(backend.Matrix)))
	mux.HandleFunc("POST /v1/match", private(endpoint(backend.Match)))
	mux.HandleFunc("POST /v1/search", private(endpoint(backend.Search)))
	mux.HandleFunc("POST /v1/reverse", private(endpoint(backend.Reverse)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	}), nil
}

type validRequest interface {
	Validate() error
}

func endpoint[In validRequest, Out any](run func(context.Context, In) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			problem(w, http.StatusUnsupportedMediaType, "json_required")
			return
		}
		if r.ContentLength > maxRequestBytes {
			problem(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var input In
		if err := decoder.Decode(&input); err != nil {
			decodeProblem(w, err)
			return
		}
		if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
			decodeProblem(w, err)
			return
		}
		if input.Validate() != nil {
			problem(w, http.StatusBadRequest, "invalid_input")
			return
		}
		result, err := run(r.Context(), input)
		if err != nil {
			switch {
			case errors.Is(err, maps.ErrInvalidInput):
				problem(w, http.StatusBadRequest, "invalid_input")
			case errors.Is(err, maps.ErrNoResult):
				problem(w, http.StatusNotFound, "no_result")
			case errors.Is(err, maps.ErrNotConfigured):
				problem(w, http.StatusNotImplemented, "not_configured")
			default:
				problem(w, http.StatusServiceUnavailable, "unavailable")
			}
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
}

func decodeProblem(w http.ResponseWriter, err error) {
	var limitErr *http.MaxBytesError
	if errors.As(err, &limitErr) {
		problem(w, http.StatusRequestEntityTooLarge, "request_too_large")
		return
	}
	problem(w, http.StatusBadRequest, "invalid_json")
}

func problem(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, struct {
		Code string `json:"code"`
	}{Code: code})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
