package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/Hexcss/mongo-looker-connector/internal/registry"
)

type fakeDNS struct{ value string }

func (d *fakeDNS) LookupTXT(context.Context, string) ([]string, error) { return []string{d.value}, nil }
func (d *fakeDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
}

const site = "https://web.company.com"

func post(h http.Handler, origin, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", site+"/api/registration", strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestRegistration(t *testing.T) {
	store, err := registry.Local(t.TempDir() + "/data")
	if err != nil {
		t.Fatal(err)
	}
	dns := &fakeDNS{}
	reg := registry.Registry{Store: store, DNS: dns}
	h := handler(config{Origin: site, Publisher: "Example", Effective: "2026-12-31", Support: "support@example.org"}, reg)
	newRequest := `{"action":"prepare","origin":"https://reports.company.com"}`
	if w := post(h, "https://other.com", newRequest); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, bad := range []string{newRequest + "{}", `{"action":"approve"}`, `{"action":"prepare","origin":"https://a.org","token":"abc"}`, `{"action":"prepare","origin":"mongodb://secret"}`} {
		if w := post(h, site, bad); w.Code != 400 || strings.Contains(w.Body.String(), "secret") {
			t.Fatal(w.Code)
		}
	}
	w := post(h, site, newRequest)
	var proof struct{ ID, TXT, Name string }
	if w.Code != 200 || json.NewDecoder(w.Body).Decode(&proof) != nil || proof.Name != "_mlc.reports.company.com" || proof.TXT == "" {
		t.Fatal(w.Body.String())
	}
	confirm := `{"action":"verify","origin":"https://reports.company.com","id":"` + proof.ID + `"}`
	if w := post(h, site, strings.Replace(confirm, "verify", "prepare", 1)); w.Code != 200 || !strings.Contains(w.Body.String(), proof.TXT) {
		t.Fatal("resumed request lost its DNS instructions")
	}
	if w := post(h, site, confirm); w.Code != 422 {
		t.Fatal(w.Code)
	}
	dns.value = proof.TXT
	if w := post(h, site, confirm); w.Code != 200 || !strings.Contains(w.Body.String(), "pending") {
		t.Fatal(w.Code)
	}
	if err := reg.Decide(t.Context(), proof.ID, "https://reports.company.com", true); err != nil {
		t.Fatal(err)
	}
	status := strings.Replace(confirm, "verify", "status", 1)
	if w := post(h, site, status); w.Code != 200 || !strings.Contains(w.Body.String(), "approved") {
		t.Fatal(w.Code)
	}
	if w := post(h, site, strings.Replace(status, "reports", "other", 1)); w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestPreviewAndPages(t *testing.T) {
	h := handler(config{Origin: site, Publisher: "Example"}, registry.Registry{})
	for _, path := range []string{"/", "/register", "/setup", "/support", "/privacy", "/terms", "/assets/mark.png"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", site+path, nil))
		if w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("X-Robots-Tag") == "" {
			t.Error(path, w.Code)
		}
	}
	if w := post(h, site, `{"action":"verify","origin":"https://reports.company.com"}`); w.Code != 403 {
		t.Fatal("preview cannot submit")
	}
	if w := post(h, site, `{"action":"prepare","origin":"https://reports.company.com"}`); w.Code != 200 || !strings.Contains(w.Body.String(), "preview") {
		t.Fatal(w.Code)
	}
}

func TestSetupWithoutPublicDeploymentIgnoresIncomingConnector(t *testing.T) {
	h := handler(config{Origin: site, Publisher: "Example", Effective: "2026-12-31"}, registry.Registry{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", site+"/setup?connectorId=restricted-deployment&authuser=1", nil))
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "/support#google-consent") {
		t.Fatal("consent help must also be available to private deployments")
	}
	if strings.Contains(body, "/datasources/create") || strings.Contains(body, "restricted-deployment") || strings.Contains(body, "copy-connector") {
		t.Fatal("a request must not activate a private connector on the public setup page")
	}
}
