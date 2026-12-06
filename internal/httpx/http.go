package httpx

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	MaxResponseBytes = 2 << 20
	userAgent        = "kenya-maps-go/1"
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// Endpoint validates a trusted, fixed service URL. Plaintext HTTP is accepted
// on loopback, or on validated private/internal hosts when allowPrivateHTTP is true.
func Endpoint(raw string, allowPrivateHTTP bool) (*url.URL, error) {
	if raw == "" || strings.TrimSpace(raw) != raw || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return nil, errors.New("invalid maps endpoint")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.ForceQuery ||
		u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "#") {
		if err == nil && u != nil && u.Scheme == "" {
			return nil, errors.New("invalid maps endpoint: include a scheme such as https://maps.example.org")
		}
		return nil, errors.New("invalid maps endpoint: must not contain credentials, a query, or a fragment and must include a host")
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("invalid maps endpoint port")
		}
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == ".." {
			return nil, errors.New("invalid maps endpoint path")
		}
	}
	host := u.Hostname()
	u.Scheme = strings.ToLower(u.Scheme)
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if isLoopbackHost(host) {
			return u, nil
		}
		if allowPrivateHTTP && isPrivateOrInternalHost(host) {
			return u, nil
		}
		if allowPrivateHTTP {
			return nil, errors.New("maps plaintext HTTP endpoint must target loopback or a private/internal host")
		}
		return nil, errors.New("maps endpoint requires HTTPS")
	default:
		return nil, errors.New("maps endpoint requires HTTPS (check for a misspelled scheme such as https://)")
	}
}

func isLoopbackHost(host string) bool {
	// A trailing dot is the DNS root marker (http://localhost./, http://127.0.0.1./)
	// and still resolves to the same loopback host.
	host = strings.TrimSuffix(host, ".")
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

func isPrivateOrInternalHost(host string) bool {
	if isLoopbackHost(host) {
		return true
	}
	if addr, err := netip.ParseAddr(strings.TrimSuffix(host, ".")); err == nil {
		a := addr.Unmap()
		// Explicitly exclude link-local (169.254.0.0/16, fe80::/10) to block cloud IMDS SSRF.
		return a.IsPrivate() || cgnatPrefix.Contains(a)
	}
	lower := strings.ToLower(strings.TrimSuffix(host, "."))
	if lower == "" {
		return false
	}
	// Single-label DNS hostnames (e.g., Docker Compose / Kubernetes service names).
	if !strings.Contains(lower, ".") {
		return isValidDNSLabel(lower)
	}
	for _, suffix := range []string{".internal", ".local", ".svc", ".cluster.local", ".lan", ".home.arpa"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

func isValidDNSLabel(label string) bool {
	if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// Client constructs a hardened HTTP client with bounded timeouts, TLS 1.2+,
// disabled cookie storage, and redirects disabled.
func Client(timeout time.Duration, custom *http.Client) *http.Client {
	if custom == nil {
		custom = &http.Client{Transport: &http.Transport{
			DialContext:            (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2:      true,
			MaxIdleConns:           32,
			MaxIdleConnsPerHost:    16,
			MaxConnsPerHost:        64,
			IdleConnTimeout:        60 * time.Second,
			TLSHandshakeTimeout:    2 * time.Second,
			ResponseHeaderTimeout:  timeout,
			ExpectContinueTimeout:  time.Second,
			MaxResponseHeaderBytes: 32 << 10,
		}}
	}
	client := *custom
	// A typed-nil Transport such as (*http.Transport)(nil) would panic inside
	// RoundTrip; fall back to the default transport instead.
	if client.Transport != nil {
		if v := reflect.ValueOf(client.Transport); v.Kind() == reflect.Pointer && v.IsNil() {
			client.Transport = nil
		}
	}
	client.Timeout = timeout
	client.Jar = nil
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &client
}

// Request sends a bounded JSON HTTP request and returns status, raw body, and any transport error.
func Request(ctx context.Context, client *http.Client, base *url.URL, method, path, token string, query url.Values, payload any) (int, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		return 0, nil, errors.New("maps http client is not configured")
	}
	if base == nil {
		return 0, nil, errors.New("maps endpoint is not configured")
	}
	endpoint := base.JoinPath(path)
	if len(query) > 0 {
		endpoint.RawQuery = query.Encode()
	} else {
		endpoint.RawQuery = ""
	}
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return 0, nil, errors.New("maps request construction failed")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		// net/http can include the URL and search text in an error.
		return 0, nil, errors.New("maps transport failed")
	}
	// A custom RoundTripper may return a nil Body; treat it as empty rather
	// than panicking on Close below.
	if resp.Body == nil {
		resp.Body = io.NopCloser(bytes.NewReader(nil))
	}
	defer resp.Body.Close()
	if resp.ContentLength > MaxResponseBytes {
		return resp.StatusCode, nil, errors.New("maps response exceeds limits")
	}
	if resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
		return resp.StatusCode, nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil || len(raw) > MaxResponseBytes {
		return resp.StatusCode, nil, errors.New("maps response exceeds limits or is incomplete")
	}
	return resp.StatusCode, raw, nil
}
