package handler

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestBuildRequestOriginPortAndHeaderPreservation(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name    string
		host    string
		tls     bool
		headers map[string]string
		want    string
	}{
		{
			name: "host stripped port recovered from X-Forwarded-Port with https",
			host: "v5.yamatu.xyz",
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"X-Forwarded-Port":  "7001",
			},
			want: "https://v5.yamatu.xyz:7001",
		},
		{
			name: "X-Forwarded-Host first comma item takes precedence over Host",
			host: "127.0.0.1:8080",
			headers: map[string]string{
				"X-Forwarded-Proto": "https, http",
				"X-Forwarded-Host":  "v5.yamatu.xyz:7001, internal.proxy",
			},
			want: "https://v5.yamatu.xyz:7001",
		},
		{
			name: "default https port 443 omitted from X-Forwarded-Port",
			host: "v5.yamatu.xyz",
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"X-Forwarded-Port":  "443",
			},
			want: "https://v5.yamatu.xyz",
		},
		{
			name: "default http port 80 omitted from X-Forwarded-Port",
			host: "v5.yamatu.xyz",
			headers: map[string]string{
				"X-Forwarded-Proto": "http",
				"X-Forwarded-Port":  "80",
			},
			want: "http://v5.yamatu.xyz",
		},
		{
			name: "non-default port 8080 preserved on http",
			host: "v5.yamatu.xyz",
			headers: map[string]string{
				"X-Forwarded-Proto": "http",
				"X-Forwarded-Port":  "8080",
			},
			want: "http://v5.yamatu.xyz:8080",
		},
		{
			name: "RFC 7239 Forwarded header host and proto preserved",
			host: "127.0.0.1:8080",
			headers: map[string]string{
				"Forwarded": `for=203.0.113.10;proto=https;host="v5.yamatu.xyz:7001", for=10.0.0.1`,
			},
			want: "https://v5.yamatu.xyz:7001",
		},
		{
			name: "X-Forwarded-Host without port uses Forwarded host port fallback",
			host: "127.0.0.1:8080",
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"X-Forwarded-Host":  "v5.yamatu.xyz",
				"Forwarded":         `proto=https;host="v5.yamatu.xyz:7001"`,
			},
			want: "https://v5.yamatu.xyz:7001",
		},
		{
			name: "IPv6 bracketed host without port appends X-Forwarded-Port safely",
			host: "[2001:db8::1]",
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"X-Forwarded-Port":  "7001",
			},
			want: "https://[2001:db8::1]:7001",
		},
		{
			name: "IPv6 bracketed host with explicit port preserved",
			host: "[2001:db8::1]:7001",
			tls:  true,
			want: "https://[2001:db8::1]:7001",
		},
		{
			name: "IPv6 bracketed host with default port stays bracketed without port",
			host: "[::1]",
			headers: map[string]string{
				"X-Forwarded-Proto": "http",
				"X-Forwarded-Port":  "80",
			},
			want: "http://[::1]",
		},
		{
			name: "unsafe X-Forwarded-Host ignored safely",
			host: "v5.yamatu.xyz:7001",
			headers: map[string]string{
				"X-Forwarded-Proto": "https",
				"X-Forwarded-Host":  "evil.com/path",
			},
			want: "https://v5.yamatu.xyz:7001",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tc.host
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			c.Request = req

			got := buildRequestOrigin(c)
			if got != tc.want {
				t.Fatalf("buildRequestOrigin() = %q, want %q", got, tc.want)
			}
		})
	}

	// Verify resolvePanelOrigin falls back to buildRequestOrigin when settings is nil.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "v5.yamatu.xyz"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Port", "7001")
	c.Request = req
	if got := resolvePanelOrigin(context.Background(), nil, c); got != "https://v5.yamatu.xyz:7001" {
		t.Fatalf("resolvePanelOrigin(nil) = %q, want https://v5.yamatu.xyz:7001", got)
	}
}
