package api

import (
	"net/http"
	"testing"

	"ferrum/internal/auth"
	"ferrum/internal/services"
)

func TestServiceCatalogPermissions(t *testing.T) {
	e := newTestEnv(t)
	e.server.ConfigureServices([]services.Spec{{ID: "app", Name: "Application", Actions: map[string][]string{"check": {"/bin/true"}}}})
	const url = "/api/v1/services"
	if r := e.get(t, url, nil); r.Code != http.StatusUnauthorized {
		t.Fatal(r.Code)
	}
	admin := e.loginAs(t, "admin", "admin@example.org", "long-test-password", true)
	r := e.get(t, url, admin)
	rows := decode[[]services.Status](t, r)
	if r.Code != 200 || len(rows) != 1 || len(rows[0].Actions) != 1 {
		t.Fatal(r.Code, rows)
	}
	if r = e.do(t, http.MethodPost, url+"/app/actions/exec", map[string]string{}, admin); r.Code != 404 {
		t.Fatal(r.Code, r.Body.String())
	}
	if r = e.do(t, http.MethodPost, url+"/app/actions/check", map[string]string{}, admin); r.Code != 202 {
		t.Fatal(r.Code, r.Body.String())
	}
	if r = e.do(t, http.MethodPost, url+"/app/actions/check", map[string]string{}, admin); r.Code != 409 {
		t.Fatal(r.Code, r.Body.String())
	}
	// Demote the same account and log in again. Unscoped services must disappear.
	viewer := e.loginAs(t, "admin", "admin@example.org", "long-test-password", false)
	r = e.get(t, url, viewer)
	rows = decode[[]services.Status](t, r)
	if r.Code != 200 || len(rows) != 0 {
		t.Fatal(r.Code, rows)
	}
	if r = e.do(t, http.MethodPost, url+"/app/actions/check", map[string]string{}, viewer); r.Code != 403 {
		t.Fatal(r.Code, r.Body.String())
	}
}

func TestServiceCatalogScopedAndSessionOnly(t *testing.T) {
	a := newAccessEnv(t)
	a.grant(t, "none", map[string]string{"mine": "viewer"})
	a.server.ConfigureServices([]services.Spec{
		{ID: "visible", Name: "Visible", ConnectionID: "mine", GuestID: 101, Actions: map[string][]string{"check": {"/bin/true"}}},
		{ID: "hidden", Name: "Hidden", ConnectionID: "theirs"},
		{ID: "orphaned", Name: "Orphaned", ConnectionID: "missing"},
	})
	const url = "/api/v1/services"
	rows := decode[[]services.Status](t, a.get(t, url, a.sam))
	if len(rows) != 1 || rows[0].ID != "visible" || len(rows[0].Actions) != 0 {
		t.Fatal(rows)
	}
	enableAPI(t, a.testEnv, a.admin, true, false)
	key, _, err := a.auth().CreateAPIKey(t.Context(), a.userID(t, "admin"), "test", auth.ScopeAPI, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "API key cannot invoke service action", a.withKey(t, key, http.MethodPost, url+"/visible/actions/check", "{}"), http.StatusForbidden)
	wantCode(t, "cross-origin session cannot invoke service action", a.doWithHeaders(t, http.MethodPost, url+"/visible/actions/check", map[string]string{}, a.admin, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}), http.StatusForbidden)
}
