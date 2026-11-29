package cloud

import (
	"errors"
	"testing"
	"time"
)

func TestSavedImageName(t *testing.T) {
	m := Machine{Name: "web-1"}
	now := time.Date(2026, 11, 29, 17, 5, 0, 0, time.UTC)
	if got, err := SavedImageName("", m, now); err != nil || got != "web-1-20261129-1705" {
		t.Errorf("default = %q, %v", got, err)
	}
	if got, err := SavedImageName("web-golden", m, now); err != nil || got != "web-golden" {
		t.Errorf("%q, %v", got, err)
	}
	var verr ValidationError
	if _, err := SavedImageName("Has Space", m, now); !errors.As(err, &verr) || verr.Field != "name" {
		t.Errorf("bad name: %v", err)
	}
}

func TestCanSaveImage(t *testing.T) {
	q := Quota{DiskMB: Limit{Used: 358400, Max: 409600}}
	stopped := Machine{Status: StatusStopped, Disks: []Disk{{Root: true, SizeMB: 10240}}}
	if err := CanSaveImage(stopped, q); err != nil {
		t.Errorf("10 GB fits in 50 GB: %v", err)
	}
	var serr StateError
	if err := CanSaveImage(Machine{Status: StatusRunning}, q); !errors.As(err, &serr) {
		t.Errorf("running must be stopped first: %v", err)
	}
	big := Machine{Status: StatusStopped, Disks: []Disk{{Root: true, SizeMB: 102400}}}
	var verr ValidationError
	if err := CanSaveImage(big, q); !errors.As(err, &verr) {
		t.Errorf("100 GB doesn't fit: %v", err)
	}
	o := Offer{Images: []Image{{ID: "1"}, {ID: "2", Deletable: true}}}
	if _, err := SavedImageFor(o, "1"); !errors.As(err, &serr) {
		t.Errorf("a provider's image can't be deleted: %v", err)
	}
	if _, err := SavedImageFor(o, "3"); !errors.Is(err, ErrImageNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if img, err := SavedImageFor(o, "2"); err != nil || img.ID != "2" {
		t.Errorf("%v %v", img, err)
	}
}
