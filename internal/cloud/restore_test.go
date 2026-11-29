package cloud

import (
	"errors"
	"testing"
	"time"
)

func TestRestorePointName(t *testing.T) {
	now := time.Date(2026, 11, 29, 15, 40, 0, 0, time.UTC)
	m := Machine{RestorePoints: []RestorePoint{{ID: "0", Name: "2026-11-29-1540"}, {ID: "1", Name: "before-upgrade"}}}

	if got, err := RestorePointName("", m, now); err != nil || got != "2026-11-29-1540-2" {
		t.Errorf("default name = %q, %v; want the time, made unique", got, err)
	}
	if got, err := RestorePointName("pre-v2.1_test", m, now); err != nil || got != "pre-v2.1_test" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, bad := range []string{"before-upgrade", "has space", "-leading", "a/b", "0123456789012345678901234567890123456789x"} {
		var verr ValidationError
		if _, err := RestorePointName(bad, m, now); !errors.As(err, &verr) || verr.Field != "name" {
			t.Errorf("%q: err = %v, want a name error", bad, err)
		}
	}
}

func TestRestorePointRules(t *testing.T) {
	q := Quota{DiskMB: Limit{Used: 358400, Max: 409600}}
	running := Machine{Status: StatusRunning, RestorePointMB: 10240}
	if err := CanSaveRestorePoint(running, q); err != nil {
		t.Errorf("a 10 GB restore point fits in 50 GB: %v", err)
	}
	big := Machine{Status: StatusRunning, RestorePointMB: 51200 + 1024}
	var verr ValidationError
	if err := CanSaveRestorePoint(big, q); !errors.As(err, &verr) {
		t.Errorf("a 51 GB restore point doesn't fit: %v", err)
	}
	var serr StateError
	if err := CanSaveRestorePoint(Machine{Status: StatusStarting}, q); !errors.As(err, &serr) {
		t.Errorf("not while starting: %v", err)
	}
	if err := CanSaveRestorePoint(Machine{Status: StatusRunning, Busy: "Changing a disk"}, q); !errors.As(err, &serr) {
		t.Errorf("not while busy: %v", err)
	}
	if err := CanRestore(running); !errors.As(err, &serr) {
		t.Errorf("restoring needs a stopped machine: %v", err)
	}
	if err := CanRestore(Machine{Status: StatusStopped}); err != nil {
		t.Errorf("stopped can restore: %v", err)
	}
	if _, err := FindRestorePoint(Machine{RestorePoints: []RestorePoint{{ID: "3"}}}, "4"); !errors.Is(err, ErrRestorePointNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}
