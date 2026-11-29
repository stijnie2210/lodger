package cloud

import (
	"errors"
	"testing"
)

func TestResolveCustomSize(t *testing.T) {
	img := Image{ID: "1", Usable: true, Limits: Limits{MinCPU: 1, MaxCPU: 8, MinMemoryMB: 1024, MaxMemoryMB: 16384, MinDiskMB: 2048, DiskResizable: true}}
	ok := Spec{SizeID: CustomSizeID, CPU: 3, MemoryMB: 3584, DiskGB: 20}
	s, err := ResolveSize(ok, img)
	if err != nil || s.CPU != 3 || s.MemoryMB != 3584 || s.DiskMB != 20480 || s.ID != CustomSizeID {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err := ResolveSize(Spec{SizeID: CustomSizeID, CPU: 2, MemoryMB: 2048}, img); err != nil || s.DiskMB != 0 {
		t.Errorf("no disk means the image default: %+v %v", s, err)
	}

	cases := []struct {
		field string
		spec  Spec
	}{
		{"cpu", Spec{SizeID: CustomSizeID, CPU: 0, MemoryMB: 2048}},
		{"cpu", Spec{SizeID: CustomSizeID, CPU: 9, MemoryMB: 2048}},
		{"memory", Spec{SizeID: CustomSizeID, CPU: 1, MemoryMB: 1000}},
		{"memory", Spec{SizeID: CustomSizeID, CPU: 1, MemoryMB: 512}},
		{"memory", Spec{SizeID: CustomSizeID, CPU: 1, MemoryMB: 32768}},
		{"disk", Spec{SizeID: CustomSizeID, CPU: 1, MemoryMB: 2048, DiskGB: 1}},
	}
	for _, c := range cases {
		var verr ValidationError
		if _, err := ResolveSize(c.spec, img); !errors.As(err, &verr) || verr.Field != c.field {
			t.Errorf("%s: %+v -> %v", c.field, c.spec, err)
		}
	}

	fixed := img
	fixed.Limits.DiskResizable = false
	fixed.Limits.DiskNote = "Disk size can't be limited for containers on this storage."
	var verr ValidationError
	if _, err := ResolveSize(Spec{SizeID: CustomSizeID, CPU: 1, MemoryMB: 1024, DiskGB: 10}, fixed); !errors.As(err, &verr) || verr.Message != fixed.Limits.DiskNote {
		t.Errorf("not resizable: %v", err)
	}

	if s, err := ResolveSize(Spec{SizeID: "m"}, img); err != nil || s.CPU != 2 {
		t.Errorf("presets still resolve: %+v %v", s, err)
	}
}

func TestCustomSizeAgainstQuota(t *testing.T) {
	offer := Offer{
		Images:   []Image{{ID: "1", Usable: true}},
		Networks: []Network{{ID: "n", Usable: true}},
		Keys:     []SSHKey{{ID: "k"}},
		Quota:    Quota{CPU: Limit{Max: 4, Used: 2}, MemoryMB: Limit{Max: 8192}, VMs: Limit{Unlimited: true}},
	}
	spec := Spec{Name: "big", ImageID: "1", SizeID: CustomSizeID, CPU: 3, MemoryMB: 2048, NetworkID: "n", KeyID: "k"}
	var verr ValidationError
	if err := Validate(spec, offer); !errors.As(err, &verr) || verr.Field != "cpu" {
		t.Errorf("3 CPU with 2 left: %v", err)
	}
	spec.CPU = 2
	if err := Validate(spec, offer); err != nil {
		t.Errorf("2 CPU fits: %v", err)
	}
}
