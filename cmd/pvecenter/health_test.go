package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"pvecenter/internal/config"
)

func TestHealthURL(t *testing.T) {
	for _, tc := range []struct{ addr, cert, want string }{
		{":8080", "", "http://127.0.0.1:8080/api/v1/health"},
		{"0.0.0.0:8080", "", "http://127.0.0.1:8080/api/v1/health"},
		{"8080", "", "http://127.0.0.1:8080/api/v1/health"},
		{"192.0.2.7:9000", "", "http://192.0.2.7:9000/api/v1/health"},
		{":8443", "/tls.crt", "https://127.0.0.1:8443/api/v1/health"},
	} {
		if got := healthURL(config.ServerConfig{Addr: tc.addr, TLSCertFile: tc.cert}); got != tc.want {
			t.Errorf("healthURL(%q, %q) = %q, want %q", tc.addr, tc.cert, got, tc.want)
		}
	}
}

// The probe must succeed against a server using a certificate that doesn't
// name the loopback address — that is every real deployment.
func TestProbeHealthOverTLS(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cfg := config.ServerConfig{Addr: u.Host, TLSCertFile: "set"}
	if err := probeHealth(cfg); err != nil {
		t.Fatalf("healthy TLS server reported unhealthy: %v", err)
	}
	status = http.StatusServiceUnavailable
	if err := probeHealth(cfg); err == nil {
		t.Fatal("a 503 must be reported as unhealthy")
	}
}
