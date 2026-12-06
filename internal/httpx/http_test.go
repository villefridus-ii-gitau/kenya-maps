package httpx_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-maps/internal/httpx"
)

func TestEndpointValidation(t *testing.T) {
	cases := []struct {
		name             string
		raw              string
		allowPrivateHTTP bool
		ok               bool
	}{
		{"https standard", "https://maps.example.org", false, true},
		{"https uppercase scheme", "HTTPS://maps.example.org/base", false, true},
		{"https with port", "https://maps.example.org:8443/v1", false, true},
		{"http localhost", "http://localhost:8086", false, true},
		{"http subdomain localhost", "http://api.localhost:8086", false, true},
		{"http ipv4 loopback", "http://127.0.0.1:8086", false, true},
		{"http ipv6 loopback", "http://[::1]:8086", false, true},
		{"http public rejected", "http://maps.example.org", false, false},
		{"http public still rejected with private flag", "http://maps.example.org", true, false},
		{"http public ip rejected with private flag", "http://8.8.8.8:8080", true, false},
		{"http ipv4-mapped public ip rejected", "http://[::ffff:8.8.8.8]:8080", true, false},
		{"http imds link-local rejected", "http://169.254.169.254", true, false},
		{"http ipv6 link-local rejected", "http://[fe80::1]:8080", true, false},
		{"http docker service allowed with flag", "http://valhalla:8002", true, true},
		{"http docker service rejected without flag", "http://valhalla:8002", false, false},
		{"http rfc1918 10/8 allowed with flag", "http://10.10.0.5:8080", true, true},
		{"http rfc1918 172.16/12 allowed with flag", "http://172.18.0.3:8080", true, true},
		{"http rfc1918 192.168/16 allowed with flag", "http://192.168.1.50:8080", true, true},
		{"http cgnat 100.64/10 allowed with flag", "http://100.64.1.2:8080", true, true},
		{"http ipv6 ula allowed with flag", "http://[fd00::1]:8080", true, true},
		{"http cluster.local allowed with flag", "http://maps.default.svc.cluster.local:8080", true, true},
		{"http .internal allowed with flag", "http://maps.internal:8080", true, true},
		{"empty rejected", "", true, false},
		{"leading space rejected", " https://maps.example.org", true, false},
		{"control char rejected", "https://maps.example.org/\n", true, false},
		{"userinfo rejected", "https://user:pass@maps.example.org", true, false},
		{"query rejected", "https://maps.example.org?a=1", true, false},
		{"empty query rejected", "https://maps.example.org?", true, false},
		{"fragment rejected", "https://maps.example.org#frag", true, false},
		{"trailing hash rejected", "https://maps.example.org#", true, false},
		{"path traversal rejected", "https://maps.example.org/a/../b", true, false},
		{"invalid port rejected", "https://maps.example.org:99999", true, false},
		{"zero port rejected", "https://maps.example.org:0", true, false},
		{"ftp scheme rejected", "ftp://maps.example.org", true, false},
		{"file scheme rejected", "file:///etc/passwd", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := httpx.Endpoint(tc.raw, tc.allowPrivateHTTP)
			if tc.ok && err != nil {
				t.Fatalf("expected valid endpoint %q, got %v", tc.raw, err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("expected error for %q, got %v", tc.raw, u)
			}
		})
	}
}

func TestRequestBoundsAndSanitizedErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/declared-big":
			w.Header().Set("Content-Length", fmt.Sprintf("%d", httpx.MaxResponseBytes+10))
			w.WriteHeader(http.StatusOK)
		case "/chunked-big":
			flusher, _ := w.(http.Flusher)
			w.WriteHeader(http.StatusOK)
			chunk := strings.Repeat("a", 64<<10)
			for range 40 {
				_, _ = fmt.Fprint(w, chunk)
				if flusher != nil {
					flusher.Flush()
				}
			}
		case "/no-content":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		}
	}))
	defer server.Close()

	base, err := httpx.Endpoint(server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	client := httpx.Client(2*time.Second, nil)

	if _, _, err := httpx.Request(t.Context(), client, base, http.MethodGet, "declared-big", "", nil, nil); err == nil {
		t.Fatal("expected error for oversized declared Content-Length")
	}
	if _, _, err := httpx.Request(t.Context(), client, base, http.MethodGet, "chunked-big", "", nil, nil); err == nil {
		t.Fatal("expected error for oversized chunked body")
	}
	status, raw, err := httpx.Request(t.Context(), client, base, http.MethodGet, "no-content", "", nil, nil)
	if err != nil || status != http.StatusNoContent || len(raw) != 0 {
		t.Fatalf("unexpected 204 result: status=%d len=%d err=%v", status, len(raw), err)
	}

	// Transport error must never echo the query or secret search text.
	deadServer := httptest.NewServer(http.NotFoundHandler())
	deadURL := deadServer.URL
	deadServer.Close()
	deadBase, _ := httpx.Endpoint(deadURL, false)
	_, _, err = httpx.Request(t.Context(), client, deadBase, http.MethodGet, "api", "", map[string][]string{"q": {"SensitivePatientAddress"}}, nil)
	if err == nil || strings.Contains(err.Error(), "SensitivePatientAddress") {
		t.Fatalf("transport error leaked query or was nil: %v", err)
	}

	// A custom transport returning a nil Body must not panic.
	nilBodyClient := httpx.Client(2*time.Second, &http.Client{Transport: roundTripFunc(
		func(_ *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, nil
		})})
	status, raw, err = httpx.Request(t.Context(), nilBodyClient, base, http.MethodGet, "ok", "", nil, nil)
	if err != nil || status != http.StatusOK || len(raw) != 0 {
		t.Fatalf("nil-body transport: status=%d raw=%q err=%v", status, raw, err)
	}

	// Canceled context propagates context.Canceled cleanly.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := httpx.Request(ctx, client, base, http.MethodGet, "ok", "", nil, nil); err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
