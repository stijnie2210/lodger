package opennebula

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOneGateDownOnlyOnServerErrors(t *testing.T) {
	code := http.StatusBadGateway
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(code)
	}))
	defer srv.Close()
	e := &Engine{gates: map[string]gateCheck{}, http: srv.Client()}

	if !e.oneGateDown(srv.URL) {
		t.Error("a 502 means OneGate is down")
	}
	code = http.StatusUnauthorized
	if !e.oneGateDown(srv.URL) || calls != 1 {
		t.Errorf("the answer is kept for a minute (calls %d)", calls)
	}
	e.gates[srv.URL] = gateCheck{at: time.Now().Add(-2 * gateRecheck), down: true}
	if e.oneGateDown(srv.URL) {
		t.Error("a 401 means OneGate is up and wants a token")
	}
	if e.oneGateDown("http://127.0.0.1:1") {
		t.Error("an endpoint Lodger can't reach may still be reachable from the machine")
	}
	if e.oneGateDown("") {
		t.Error("no endpoint, nothing to check")
	}
}
