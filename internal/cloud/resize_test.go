package cloud

import (
	"errors"
	"testing"
)

func TestValidateResize(t *testing.T) {
	m := Machine{Status: StatusRunning, CPU: 1, MemoryMB: 1024}
	img := Image{Limits: Limits{MinCPU: 1, MaxCPU: 4, MinMemoryMB: 512, MaxMemoryMB: 8192}}
	q := Quota{CPU: Limit{Used: 18, Max: 20}, MemoryMB: Limit{Used: 39936, Max: 40960}}

	if s, err := ValidateResize(m, img, q, 2, 2048); err != nil || s.CPU != 2 || s.MemoryMB != 2048 {
		t.Errorf("one more CPU and 1 GB fit exactly: %+v %v", s, err)
	}
	field := func(err error) string {
		var verr ValidationError
		if errors.As(err, &verr) {
			return verr.Field
		}
		return ""
	}
	cases := []struct {
		cpu, mem int
		field    string
	}{
		{1, 1024, "cpu"},
		{4, 1024, "cpu"},
		{1, 2560, "memory"},
		{5, 1024, "cpu"},
		{1, 1000, "memory"},
	}
	for _, c := range cases {
		if _, err := ValidateResize(m, img, q, c.cpu, c.mem); field(err) != c.field {
			t.Errorf("%d CPU, %d MB: err = %v, want a %s error", c.cpu, c.mem, err, c.field)
		}
	}
	if _, err := ValidateResize(Machine{Status: StatusStopped, CPU: 4, MemoryMB: 8192}, img, q, 1, 1024); err != nil {
		t.Errorf("shrinking needs no quota: %v", err)
	}
	var serr StateError
	if _, err := ValidateResize(Machine{Status: StatusStarting, CPU: 1, MemoryMB: 1024}, img, q, 2, 2048); !errors.As(err, &serr) {
		t.Errorf("not while starting: %v", err)
	}
	if _, err := ValidateResize(Machine{Status: StatusRunning, Busy: "Restoring", CPU: 1, MemoryMB: 1024}, img, q, 2, 2048); !errors.As(err, &serr) {
		t.Errorf("not while busy: %v", err)
	}
}
