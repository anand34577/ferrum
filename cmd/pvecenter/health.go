package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"time"

	"pvecenter/internal/config"
)

// healthURL is where a probe running next to the server can reach it: the
// configured port, over whichever scheme the server actually speaks. A
// wildcard listen address is probed on loopback; a specific one is used as
// is, since the server isn't listening anywhere else.
func healthURL(srv config.ServerConfig) string {
	host, port, err := net.SplitHostPort(srv.Addr)
	if err != nil {
		host, port = "", srv.Addr // bare port
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	scheme := "http"
	if srv.TLSCertFile != "" {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port) + "/api/v1/health"
}

// probeHealth is the container HEALTHCHECK. The certificate isn't verified:
// it is issued for the public name, never for the loopback address probed
// here, and nothing secret crosses this connection.
func probeHealth(srv config.ServerConfig) error {
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // loopback probe, see above
		},
	}
	resp, err := client.Get(healthURL(srv))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned %s", resp.Status)
	}
	return nil
}
