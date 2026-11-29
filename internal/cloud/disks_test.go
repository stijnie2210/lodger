package cloud

import (
	"errors"
	"testing"
)

func TestValidateDisk(t *testing.T) {
	q := Quota{DiskMB: Limit{Max: 20480, Used: 10240}}
	if err := ValidateDisk(10, q); err != nil {
		t.Errorf("10 GB fits in 10 GB left: %v", err)
	}
	var verr ValidationError
	if err := ValidateDisk(11, q); !errors.As(err, &verr) || verr.Field != "sizeGB" {
		t.Errorf("11 GB doesn't fit: %v", err)
	}
	if err := ValidateDisk(0, Quota{DiskMB: Limit{Unlimited: true}}); err == nil {
		t.Error("zero GB is not a disk")
	}
	if err := ValidateDisk(500, Quota{DiskMB: Limit{Unlimited: true}}); err != nil {
		t.Errorf("unlimited quota: %v", err)
	}
	var serr StateError
	if err := CanChangeDisks(StatusStarting); !errors.As(err, &serr) {
		t.Errorf("busy machine: %v", err)
	}
	if err := CanChangeDisksOf(Machine{Status: StatusRunning, Busy: "Changing a disk"}); !errors.As(err, &serr) {
		t.Errorf("busy machine: %v", err)
	}
	if CanChangeDisks(StatusStopped) != nil || CanChangeDisks(StatusRunning) != nil {
		t.Error("running and stopped machines can change disks")
	}
}
