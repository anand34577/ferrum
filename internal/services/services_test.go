package services

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	valid := Spec{ID: "app", Name: "Application", HealthURL: "https://example.org/health"}
	if err := Validate([]Spec{valid}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Spec{
		{ID: "../app", Name: "App"}, {ID: "a", Name: "App", GuestID: 1},
		{ID: "a", Name: "App", HealthURL: "file:///etc/passwd"}, {ID: "a", Name: "App", Link: "javascript:alert(1)"},
		{ID: "a", Name: "App", HealthURL: "https://user:pass@example.org/"}, {ID: "a", Name: "App", Latest: Source{File: "relative"}},
		{ID: "a", Name: "App", Latest: Source{URL: "https://example.org", MaxAgeSeconds: 10}},
		{ID: "a", Name: "App", Actions: map[string][]string{"update": {"sh", "-c", "true"}}},
		{ID: "a", Name: "App", Actions: map[string][]string{"exec": {"/bin/true"}}},
	} {
		if Validate([]Spec{bad}) == nil {
			t.Errorf("accepted invalid spec: %+v", bad)
		}
	}
	if Validate([]Spec{valid, valid}) == nil {
		t.Fatal("duplicate ID accepted")
	}
}

func TestProbeAndVersion(t *testing.T) {
	var redirects atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			fmt.Fprint(w, "ready")
		case "/redirect":
			http.Redirect(w, r, "/target", http.StatusFound)
		case "/target":
			redirects.Add(1)
			fmt.Fprint(w, "ready")
		case "/huge":
			fmt.Fprint(w, strings.Repeat("x", maxBody+1))
		default:
			fmt.Fprintf(w, `{"rows":[{"installed":"1","latest":"2","state":"update"}],"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339))
		}
	}))
	defer server.Close()
	s := Spec{ID: "app", Name: "App", HealthURL: server.URL + "/health", HealthContains: "ready", Installed: Source{URL: server.URL, Pointer: "/rows/0/installed"}, Latest: Source{URL: server.URL, Pointer: "/rows/0/latest"}, UpdateState: Source{URL: server.URL, Pointer: "/rows/0/state", TimestampPointer: "/timestamp", MaxAgeSeconds: 60}}
	m := New([]Spec{s}, nil)
	m.pollOne(t.Context(), s, true)
	row := m.List()[0]
	if row.Health != "healthy" || row.Installed != "1" || row.Latest != "2" || row.Updates != "update" {
		t.Fatalf("%+v", row)
	}
	s.HealthURL = server.URL + "/redirect"
	m.pollOne(t.Context(), s, false)
	if redirects.Load() != 0 || m.List()[0].Health != "unhealthy" {
		t.Fatal("followed redirect or accepted redirect as healthy")
	}
	s.HealthURL = server.URL + "/huge"
	m.pollOne(t.Context(), s, false)
	if m.List()[0].Health != "unhealthy" {
		t.Fatal("accepted oversized body")
	}
	s.HealthURL = server.URL + "/health"
	s.HealthContains = "missing"
	m.pollOne(t.Context(), s, false)
	if m.List()[0].Health != "unhealthy" {
		t.Fatal("accepted incorrect body")
	}
	s.UpdateState = Source{}
	m.pollOne(t.Context(), s, true)
	if m.List()[0].Updates != "different" {
		t.Fatal("version mismatch incorrectly classified")
	}
}

func TestStaleFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "versions.json")
	if err := os.WriteFile(file, []byte(`{"version":"1","timestamp":"2000-01-01T00:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	m := New(nil, nil)
	if v, ok := m.value(t.Context(), Source{File: file, Pointer: "/version", MaxAgeSeconds: 60}); !ok || v != "1" {
		t.Fatal("fresh file rejected")
	}
	if _, ok := m.value(t.Context(), Source{File: file, Pointer: "/version", TimestampPointer: "/timestamp", MaxAgeSeconds: 60}); ok {
		t.Fatal("stale report accepted")
	}
}

func TestActions(t *testing.T) {
	m := New([]Spec{{ID: "app", Name: "App", Actions: map[string][]string{"check": {"/bin/true"}, "update": {"/bin/false"}}}}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := m.Start("app", "exec", nil); err != ErrAction {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	if err := m.Start("app", "check", func(v string) { done <- v }); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("app", "update", nil); err != ErrBusy {
		t.Fatal(err)
	}
	go m.Run(ctx)
	for _, expected := range []string{"succeeded", "failed"} {
		select {
		case v := <-done:
			if v != expected {
				t.Fatalf("got %s, expected %s", v, expected)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("action did not finish")
		}
		if expected == "succeeded" {
			if err := m.Start("app", "update", func(v string) { done <- v }); err != nil {
				t.Fatal(err)
			}
		}
	}
}
