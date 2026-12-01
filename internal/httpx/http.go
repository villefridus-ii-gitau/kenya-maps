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
	"net/url"
	"strings"
	"time"
)

const MaxResponseBytes = 2 << 20

// Endpoint validates a trusted, fixed service URL. Plaintext is accepted on
// loopback or on a private network explicitly selected by the caller.
func Endpoint(raw string, allowPrivateHTTP bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.ForceQuery ||
		u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "#") {
		return nil, errors.New("invalid maps endpoint")
	}
	ip := net.ParseIP(u.Hostname())
	loopback := strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && (loopback || allowPrivateHTTP)) {
		return nil, errors.New("maps endpoint requires HTTPS")
	}
	return u, nil
}

func Client(timeout time.Duration, custom *http.Client) *http.Client {
	if custom == nil {
		custom = &http.Client{Transport: &http.Transport{
			DialContext:            (&net.Dialer{Timeout: 2 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			ForceAttemptHTTP2:      true,
			MaxIdleConns:           16,
			MaxIdleConnsPerHost:    8,
			MaxConnsPerHost:        32,
			IdleConnTimeout:        60 * time.Second,
			TLSHandshakeTimeout:    2 * time.Second,
			MaxResponseHeaderBytes: 32 << 10,
		}}
	}
	client := *custom
	client.Timeout = timeout
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &client
}

func Request(ctx context.Context, client *http.Client, base *url.URL, method, path, token string, query url.Values, payload any) (int, []byte, error) {
	endpoint := base.JoinPath(path)
	endpoint.RawQuery = query.Encode()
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
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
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
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if err != nil || len(raw) > MaxResponseBytes {
		return resp.StatusCode, nil, errors.New("maps response exceeds limits or is incomplete")
	}
	return resp.StatusCode, raw, nil
}
