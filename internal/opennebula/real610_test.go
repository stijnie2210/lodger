package opennebula

import (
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
		if ip, err := freeIP(v, got["mac-first"].arID); err != nil || ip != "172.16.100.200" {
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
	if ip, err := freeIP(v, "1"); err != nil || ip != "10.42.7.4" {
		t.Errorf("got %q %v", ip, err)
	}
	v.ARs[1].Leases = append(v.ARs[1].Leases, vn.Lease{IP: "10.42.7.4"})
	if _, err := freeIP(v, "1"); err == nil {
		t.Error("a full range should be an error")
	}
}
