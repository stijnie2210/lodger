package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stijnie2210/lodger/internal/cloud"
	"github.com/stijnie2210/lodger/internal/demo"
)

func newTestServer(t *testing.T) http.Handler {
	assets := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html><title>Lodger</title>")},
		"assets/app-abc.js": {Data: []byte("console.log(1)")},
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(demo.New(t.TempDir(), nil), assets, log, []string{"localhost", "127.0.0.1", "::1"}, testToken)
}

const testToken = "test-token-0123456789abcdefghijklmnopqrstu"

func do(h http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "127.0.0.1:7878"
	if _, set := headers["Authorization"]; !set {
		req.Header.Set("Authorization", "Bearer "+testToken)
	}
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateFlow(t *testing.T) {
	h := newTestServer(t)

	rec := do(h, "GET", "/api/offer", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("offer: %d %s", rec.Code, rec.Body)
	}
	var offer cloud.Offer
	json.Unmarshal(rec.Body.Bytes(), &offer)

	body := `{"name":"api-1","imageId":"1","sizeId":"s","networkId":"14","keyId":"` + offer.Keys[0].ID + `"}`
	rec = do(h, "POST", "/api/machines", body, map[string]string{"Content-Type": "application/json", "Sec-Fetch-Site": "same-origin"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var m cloud.Machine
	json.Unmarshal(rec.Body.Bytes(), &m)

	rec = do(h, "GET", "/api/machines/"+m.ID, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"api-1"`) {
		t.Errorf("get: %d %s", rec.Code, rec.Body)
	}

	rec = do(h, "DELETE", "/api/machines/"+m.ID, "", nil)
	if rec.Code != http.StatusAccepted {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
}

func TestValidationErrorNamesTheField(t *testing.T) {
	h := newTestServer(t)
	rec := do(h, "POST", "/api/machines", `{"name":"Bad Name!","imageId":"1","sizeId":"s","networkId":"14","keyId":"x"}`, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"name"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestUnknownFieldsAndMissingMachine(t *testing.T) {
	h := newTestServer(t)
	if rec := do(h, "POST", "/api/machines", `{"name":"a","gpu":4}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/machines/999999", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("missing machine: %d", rec.Code)
	}
}

func TestRejectsOtherHosts(t *testing.T) {
	h := newTestServer(t)
	rec := do(h, "GET", "/api/offer", "", map[string]string{"Host": "evil.example:7878"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("rebinding host: %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/offer", "", map[string]string{"Host": "[::1]:7878"}); rec.Code != http.StatusOK {
		t.Errorf("ipv6 loopback: %d", rec.Code)
	}
}

func TestRejectsCrossOriginWrites(t *testing.T) {
	h := newTestServer(t)
	rec := do(h, "DELETE", "/api/machines/100", "", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site delete: %d", rec.Code)
	}
}

func TestServesSPA(t *testing.T) {
	h := newTestServer(t)
	rec := do(h, "GET", "/machines/100", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Lodger</title>") {
		t.Errorf("deep link: %d %s", rec.Code, rec.Body)
	}
	rec = do(h, "GET", "/assets/app-abc.js", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset: %d %v", rec.Code, rec.Header())
	}
	if rec := do(h, "GET", "/api/nope", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown api: %d", rec.Code)
	}
}

func TestScopeParameter(t *testing.T) {
	h := newTestServer(t)
	var mine, all []cloud.Machine
	json.Unmarshal(do(h, "GET", "/api/machines", "", nil).Body.Bytes(), &mine)
	json.Unmarshal(do(h, "GET", "/api/machines?scope=group", "", nil).Body.Bytes(), &all)
	if len(all) <= len(mine) {
		t.Errorf("scope=group should show more than mine: %d vs %d", len(all), len(mine))
	}
	var legacy []cloud.Machine
	json.Unmarshal(do(h, "GET", "/api/machines?scope=all", "", nil).Body.Bytes(), &legacy)
	if len(legacy) != len(all) {
		t.Errorf("old scope=all links should still show the group: %d vs %d", len(legacy), len(all))
	}
}

func TestEngineInfo(t *testing.T) {
	h := newTestServer(t)
	var info cloud.EngineInfo
	json.Unmarshal(do(h, "GET", "/api/engine", "", nil).Body.Bytes(), &info)
	if info.Name != "Demo" || info.ScopeKind != "group" || info.Scope != "demo" || !info.Owners {
		t.Errorf("%+v", info)
	}
}

func TestStopStartEndpoints(t *testing.T) {
	h := newTestServer(t)
	var ms []cloud.Machine
	json.Unmarshal(do(h, "GET", "/api/machines", "", nil).Body.Bytes(), &ms)
	var id string
	for _, m := range ms {
		if m.Status == cloud.StatusRunning {
			id = m.ID
		}
	}
	if rec := do(h, "POST", "/api/machines/"+id+"/start", "", nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stopped machine") {
		t.Errorf("start running: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/machines/"+id+"/stop", "", nil); rec.Code != http.StatusAccepted {
		t.Errorf("stop: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/machines/999999/stop", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("stop missing: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/machines/"+id+"/stop", "", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}); rec.Code != http.StatusForbidden {
		t.Errorf("cross-site stop: %d", rec.Code)
	}
}

func TestDiskEndpoints(t *testing.T) {
	h := newTestServer(t)
	var ms []cloud.Machine
	json.Unmarshal(do(h, "GET", "/api/machines", "", nil).Body.Bytes(), &ms)
	var id string
	for _, m := range ms {
		if m.Status == cloud.StatusRunning {
			id = m.ID
		}
	}
	if rec := do(h, "POST", "/api/machines/"+id+"/disks", `{"sizeGB":10}`, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/machines/"+id+"/disks", `{"sizeGB":0}`, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "sizeGB") {
		t.Errorf("zero GB: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "POST", "/api/machines/"+id+"/disks", `{"size":10}`, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("wrong field: %d", rec.Code)
	}
	var m cloud.Machine
	json.Unmarshal(do(h, "GET", "/api/machines/"+id, "", nil).Body.Bytes(), &m)
	if len(m.Disks) != 2 {
		t.Fatalf("%+v", m.Disks)
	}
	if rec := do(h, "DELETE", "/api/machines/"+id+"/disks/"+m.Disks[1].ID, "", nil); rec.Code != http.StatusAccepted {
		t.Errorf("remove: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "DELETE", "/api/machines/"+id+"/disks/99", "", nil); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "disk") {
		t.Errorf("missing disk: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, "DELETE", "/api/machines/"+id+"/disks/0", "", nil); rec.Code != http.StatusConflict {
		t.Errorf("root disk: %d %s", rec.Code, rec.Body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/", "/api/engine", "/machines/100"} {
		hd := do(h, "GET", path, "", nil).Header()
		csp := hd.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe") {
			t.Errorf("%s: CSP allows unsafe sources: %q", path, csp)
		}
		if hd.Get("X-Frame-Options") != "DENY" || hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers %v", path, hd)
		}
	}
	if cc := do(h, "GET", "/api/machines", "", nil).Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("API answers aren't stored by the browser: %q", cc)
	}
	rec := do(h, "GET", "/api/offer", "", map[string]string{"Host": "evil.example"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("a foreign host is refused before anything else: %d", rec.Code)
	}
}

func TestTokenGuardsTheAPI(t *testing.T) {
	h := newTestServer(t)
	for _, auth := range []string{"", "Bearer wrong", "Bearer " + testToken + "x", "Basic " + testToken, testToken} {
		for _, req := range [][2]string{{"GET", "/api/machines"}, {"GET", "/api/offer"}, {"DELETE", "/api/machines/100"}, {"POST", "/api/machines/100/stop"}} {
			if rec := do(h, req[0], req[1], "", map[string]string{"Authorization": auth}); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with %q: %d, want 401", req[0], req[1], auth, rec.Code)
			}
		}
	}
	if rec := do(h, "GET", "/api/machines", "", nil); rec.Code != http.StatusOK {
		t.Errorf("with the token: %d", rec.Code)
	}
	for _, path := range []string{"/", "/assets/app-abc.js", "/machines/100"} {
		if rec := do(h, "GET", path, "", map[string]string{"Authorization": ""}); rec.Code != http.StatusOK {
			t.Errorf("the page itself loads without the token, so it can ask for it: %s %d", path, rec.Code)
		}
	}
	if rec := do(h, "GET", "/api/machines", "", map[string]string{"Authorization": "", "Host": "evil.example"}); rec.Code != http.StatusForbidden {
		t.Errorf("a foreign host is still refused first: %d", rec.Code)
	}
}

func TestNoTokenMeansOpen(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := New(demo.New(t.TempDir(), nil), fstest.MapFS{"index.html": {Data: []byte("x")}}, log, []string{"127.0.0.1"}, "")
	if rec := do(h, "GET", "/api/machines", "", map[string]string{"Authorization": ""}); rec.Code != http.StatusOK {
		t.Errorf("the demo runs without a token: %d", rec.Code)
	}
}
