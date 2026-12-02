package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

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

type extendedGeocoder interface {
	Geocode(context.Context, maps.GeocodeRequest) ([]maps.Place, error)
	ReverseSearch(context.Context, maps.ReverseSearchRequest) ([]maps.Place, error)
}

type roadSnapper interface {
	Snap(context.Context, maps.SnapRequest) (maps.SnapResult, error)
}

const (
	maxRequestBytes      = 32 << 10
	maxRotationTokens    = 4
	defaultReadyCacheTTL = 500 * time.Millisecond
)

// Options configures the authenticated HTTP API handler.
type Options struct {
	Backend       Backend
	Tokens        []string
	Concurrency   int
	ReadyCacheTTL time.Duration // 0 uses 500ms default; negative disables caching
	Logger        *slog.Logger  // Optional privacy-safe request logger (no coordinates/queries/tokens)
}

func New(backend Backend, token string, concurrency int) (http.Handler, error) {
	return NewWithOptions(Options{
		Backend:     backend,
		Tokens:      []string{token},
		Concurrency: concurrency,
	})
}

func NewWithOptions(opts Options) (http.Handler, error) {
	if opts.Backend == nil || opts.Concurrency < 1 || opts.Concurrency > 64 {
		return nil, errors.New("maps backend and a concurrency limit from 1 to 64 are required")
	}
	if len(opts.Tokens) == 0 || len(opts.Tokens) > maxRotationTokens {
		return nil, errors.New("between 1 and 4 maps API tokens are required")
	}
	tokenHashes := make([][32]byte, 0, len(opts.Tokens))
	seen := make(map[[32]byte]struct{}, len(opts.Tokens))
	for _, tok := range opts.Tokens {
		if err := maps.ValidateToken(tok); err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(tok))
		if _, dup := seen[sum]; !dup {
			seen[sum] = struct{}{}
			tokenHashes = append(tokenHashes, sum)
		}
	}
	readyTTL := opts.ReadyCacheTTL
	if readyTTL == 0 {
		readyTTL = defaultReadyCacheTTL
	}

	slots := make(chan struct{}, opts.Concurrency)
	readiness := newReadyProbe(opts.Backend.Ready, readyTTL)
	var reqSeq atomic.Uint64

	private := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !authorizeBearer(r.Header.Get("Authorization"), tokenHashes) {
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
		if !readiness.Check(r.Context()) {
			problem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/route", private(endpoint(opts.Backend.Route)))
	mux.HandleFunc("POST /v1/matrix", private(endpoint(opts.Backend.Matrix)))
	mux.HandleFunc("POST /v1/match", private(endpoint(opts.Backend.Match)))
	mux.HandleFunc("POST /v1/search", private(endpoint(opts.Backend.Search)))
	mux.HandleFunc("POST /v1/reverse", private(endpoint(opts.Backend.Reverse)))
	geocoder, _ := opts.Backend.(extendedGeocoder)
	mux.HandleFunc("POST /v1/geocode", private(endpoint(func(ctx context.Context, in maps.GeocodeRequest) ([]maps.Place, error) {
		if geocoder == nil {
			return nil, maps.ErrNotConfigured
		}
		return geocoder.Geocode(ctx, in)
	})))
	mux.HandleFunc("POST /v1/reverse-search", private(endpoint(func(ctx context.Context, in maps.ReverseSearchRequest) ([]maps.Place, error) {
		if geocoder == nil {
			return nil, maps.ErrNotConfigured
		}
		return geocoder.ReverseSearch(ctx, in)
	})))
	snapper, _ := opts.Backend.(roadSnapper)
	mux.HandleFunc("POST /v1/snap", private(endpoint(func(ctx context.Context, in maps.SnapRequest) (maps.SnapResult, error) {
		if snapper == nil {
			return maps.SnapResult{}, maps.ErrNotConfigured
		}
		return snapper.Snap(ctx, in)
	})))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := requestID(r.Header.Get("X-Request-Id"), &reqSeq)
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("X-Request-Id", reqID)

		rec := &statusRecorder{ResponseWriter: w}
		defer func() {
			method, route := requestLogLabels(r)
			if recovered := recover(); recovered != nil {
				if opts.Logger != nil {
					opts.Logger.Error("maps handler panic",
						"request_id", reqID,
						"method", method,
						"path", route,
					)
				}
				if !rec.wroteHeader {
					problem(rec, http.StatusInternalServerError, "internal_error")
				}
			}
			if opts.Logger != nil {
				status := rec.status
				if status == 0 {
					status = http.StatusOK
				}
				// Log only method, route path, status, duration, and request_id:
				// never log raw paths, query parameters, or request bodies.
				opts.Logger.Info("maps request",
					"request_id", reqID,
					"method", method,
					"path", route,
					"status", status,
					"duration_ms", time.Since(start).Milliseconds(),
				)
			}
		}()

		mux.ServeHTTP(rec, r)
	}), nil
}

func authorizeBearer(header string, tokenHashes [][32]byte) bool {
	if len(header) < 8 || !strings.EqualFold(header[:7], "Bearer ") {
		return false
	}
	candidate := sha256.Sum256([]byte(header[7:]))
	matched := 0
	// Compare against every configured token without short-circuiting so timing
	// does not reveal which rotation slot matched.
	for i := range tokenHashes {
		matched |= subtle.ConstantTimeCompare(tokenHashes[i][:], candidate[:])
	}
	return matched == 1
}

type readyProbe struct {
	check   func(context.Context) bool
	ttl     time.Duration
	timeout time.Duration

	mu       sync.Mutex
	hasCache bool
	cached   bool
	expiry   time.Time
	inflight *readyFlight
}

type readyFlight struct {
	done chan struct{}
	ok   bool // Written before done closes; immutable once published.
}

func newReadyProbe(check func(context.Context) bool, ttl time.Duration) *readyProbe {
	return &readyProbe{check: check, ttl: ttl, timeout: 2 * time.Second}
}

func (p *readyProbe) Check(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	p.mu.Lock()
	if p.ttl > 0 && p.hasCache && time.Now().Before(p.expiry) {
		ok := p.cached
		p.mu.Unlock()
		return ok
	}
	flight := p.inflight
	if flight == nil {
		flight = &readyFlight{done: make(chan struct{})}
		p.inflight = flight
		go p.run(flight)
	}
	p.mu.Unlock()

	select {
	case <-flight.done:
		return flight.ok
	case <-ctx.Done():
		return false
	}
}

func (p *readyProbe) run(flight *readyFlight) {
	// The worker is shared by concurrent readiness requests. Cancellation of
	// one request must not cancel the checks for other waiting callers.
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	ok := p.safeCheck(ctx)

	p.mu.Lock()
	defer p.mu.Unlock()
	flight.ok = ok
	if p.ttl > 0 {
		p.cached = ok
		p.hasCache = true
		p.expiry = time.Now().Add(p.ttl)
	}
	p.inflight = nil
	close(flight.done)
}

func (p *readyProbe) safeCheck(ctx context.Context) (ok bool) {
	// This runs outside the HTTP handler's panic recovery. A provider bug must
	// fail this probe closed, not crash the process or strand other waiters.
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return p.check(ctx) && ctx.Err() == nil
}

func requestLogLabels(r *http.Request) (method, route string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		method = r.Method
	default:
		method = "OTHER"
	}
	// Every registered pattern is a fixed method and path. An unmatched
	// request may carry user-supplied data in the path, so never log URL.Path.
	_, route, ok := strings.Cut(r.Pattern, " ")
	if !ok {
		route = "unmatched"
	}
	return method, route
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status = code
		r.wroteHeader = true
		r.ResponseWriter.WriteHeader(code)
	}
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(p)
}

func requestID(incoming string, seq *atomic.Uint64) string {
	if isSafeRequestID(incoming) {
		return incoming
	}
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return "req-" + strconv.FormatUint(seq.Add(1), 16)
}

func isSafeRequestID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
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
	encoded, err := json.Marshal(data)
	if err != nil {
		encoded = []byte(`{"code":"internal_error"}`)
		status = http.StatusInternalServerError
	}
	encoded = append(encoded, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(encoded)))
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}
