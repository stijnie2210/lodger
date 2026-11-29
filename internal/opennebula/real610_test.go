package opennebula

import (
	"errors"
	"testing"

	vn "github.com/OpenNebula/one/src/oca/go/src/goca/schemas/virtualnetwork"
)

func TestPlanOnRealPool610(t *testing.T) {
	var pool vn.Pool
	load(t, "vnet_pool_610.xml", &pool)
	got := map[string]netPlan{}
	for _, v := range pool.VirtualNetworks {
		p := plan(v)
		got[p.network.Name] = p
	}
	if p := got["mac-first"]; p.arID != "1" || !p.network.Usable {
		t.Errorf("mac-first: ar=%q %+v", p.arID, p.network)
	}
	for _, v := range pool.VirtualNetworks {
		if v.Name != "mac-first" {
			continue
		}
		if ip, err := freeIP(v, got["mac-first"].arID, nil); err != nil || ip != "172.16.100.200" {
			t.Errorf("first free IP on mac-first: %q %v", ip, err)
		}
	}
	if p := got["mac-only"]; p.network.Usable {
		t.Errorf("mac-only should be unusable: %+v", p.network)
	}
}

func TestFreeIPSkipsLeases(t *testing.T) {
	v := vn.VirtualNetwork{Name: "internal", ARs: []vn.AR{
		{ID: "0", Type: "ETHER", Size: 10},
		{ID: "1", Type: "IP4", IP: "10.42.7.2", Size: 3, Leases: []vn.Lease{{IP: "10.42.7.2"}, {IP: "10.42.7.3"}}},
	}}
	if ip, err := freeIP(v, "1", nil); err != nil || ip != "10.42.7.4" {
		t.Errorf("got %q %v", ip, err)
	}
	if ip, err := freeIP(v, "1", map[string]bool{"10.42.7.4": true}); err == nil {
		t.Errorf("skipping the last free address leaves none, got %q", ip)
	}
	if _, err := freeIP(v, "1", nil); err != nil {
		t.Errorf("one address still free: %v", err)
	}
	v.ARs[1].Leases = append(v.ARs[1].Leases, vn.Lease{IP: "10.42.7.4"})
	if _, err := freeIP(v, "1", nil); err == nil {
		t.Error("a full range should be an error")
	}
}

func TestLeaseTaken(t *testing.T) {
	err := errors.New("OpenNebula error [ACTION]: [one.template.instantiate] Error allocating a new virtual machine template. Cannot get IP/MAC lease from virtual network 1.")
	if !leaseTaken(err) {
		t.Error("the 6.10 lease error must be recognised")
	}
	if leaseTaken(errors.New("[one.template.instantiate] User [5] : Not authorized")) || leaseTaken(nil) {
		t.Error("other errors are not lease conflicts")
	}
}
