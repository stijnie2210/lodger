package opennebula

import (
	"fmt"
	"github.com/stijnie2210/lodger/internal/cloud"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	e.http.CheckRedirect = gateClient().CheckRedirect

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

func TestJobOverlay(t *testing.T) {
	e := &Engine{jobs: map[int]job{}}
	m := cloud.Machine{Status: cloud.StatusStopped}
	e.withJob(7, &m)
	if m.Busy != "" || m.Problem != "" {
		t.Errorf("no job, no change: %+v", m)
	}
	e.setJob(7, "Resizing", "")
	e.withJob(7, &m)
	if m.Busy != "Resizing" {
		t.Errorf("busy while resizing: %q", m.Busy)
	}
	e.setJob(7, "", "Resizing failed")
	m = cloud.Machine{}
	e.withJob(7, &m)
	if m.Busy != "" || m.Problem != "Resizing failed" {
		t.Errorf("a failed job leaves a problem: %+v", m)
	}
	m = cloud.Machine{Status: cloud.StatusDeleted}
	e.withJob(7, &m)
	if m.Problem != "" {
		t.Errorf("a deleted machine shows no leftover problem: %q", m.Problem)
	}
	e.jobs[7] = job{problem: "old", at: time.Now().Add(-jobProblemShown - time.Minute)}
	m = cloud.Machine{}
	e.withJob(7, &m)
	if m.Problem != "" {
		t.Errorf("an old problem is no longer shown: %q", m.Problem)
	}
	e.setJob(7, "", "")
	if _, ok := e.jobs[7]; ok {
		t.Error("clearing removes the job")
	}
	if got := resizeTemplate(cloud.Size{CPU: 2, MemoryMB: 1536}); got != "CPU=2\nVCPU=2\nMEMORY=1536" {
		t.Errorf("resize template = %q", got)
	}
}

func TestOneGateProbeIsNarrow(t *testing.T) {
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	e := &Engine{gates: map[string]gateCheck{}, http: gateClient()}
	if e.oneGateDown(redirector.URL) || hits != 0 {
		t.Errorf("a redirect is not followed (hits %d)", hits)
	}
	for _, bad := range []string{"file:///etc/passwd", "gopher://127.0.0.1:25/x", "http://user:pw@127.0.0.1/", "not a url", "//127.0.0.1"} {
		if e.oneGateDown(bad) {
			t.Errorf("%q is not probed", bad)
		}
		if _, cached := e.gates[bad]; cached {
			t.Errorf("%q is not remembered", bad)
		}
	}
	for i := 0; i < 3*maxGates; i++ {
		e.oneGateDown(fmt.Sprintf("http://127.0.0.1:1/%d", i))
	}
	if len(e.gates) > maxGates {
		t.Errorf("remembers %d endpoints, at most %d", len(e.gates), maxGates)
	}
}

func TestStartupWarnings(t *testing.T) {
	dir := t.TempDir()
	open, closed := filepath.Join(dir, "open"), filepath.Join(dir, "closed")
	os.WriteFile(open, []byte("u:p"), 0o644)
	os.WriteFile(closed, []byte("u:p"), 0o600)
	e := &Engine{}
	if w := e.Warnings(Config{Endpoint: "https://cloud.example.net/RPC2", AuthFile: closed}); len(w) != 0 {
		t.Errorf("https and a private file need no warning: %v", w)
	}
	if w := e.Warnings(Config{Endpoint: "http://127.0.0.1:2633/RPC2", AuthFile: closed}); len(w) != 0 {
		t.Errorf("http to this computer (a tunnel) needs no warning: %v", w)
	}
	w := e.Warnings(Config{Endpoint: "http://cloud.example.net:2633/RPC2", AuthFile: open})
	if len(w) != 2 || !strings.Contains(w[0], "unencrypted") || !strings.Contains(w[1], "chmod 600") {
		t.Errorf("plain http to another host and a readable auth file: %v", w)
	}
}
