package opennebula

import (
	"github.com/stijnie2210/lodger/internal/cloud"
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
