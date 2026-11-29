package incus

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lxc/incus/v6/shared/api"

	"github.com/stijnie2210/lodger/internal/cloud"
)

func load(t *testing.T, name string, v any) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func TestImages(t *testing.T) {
	var list []api.Image
	load(t, "images.json", &list)
	imgs := images(list, storage{pool: "default", driver: "zfs"})
	if len(imgs) != 3 {
		t.Fatalf("%+v", imgs)
	}
	byName := map[string]cloud.Image{}
	for _, i := range imgs {
		byName[i.Name] = i
	}
	vm := byName["ubuntu/24.04/cloud/vm"]
	if !vm.Usable || vm.Kind != cloud.KindVM || vm.User != "ubuntu" || vm.Description != "Ubuntu noble amd64 (20261128_07:42) cloud" {
		t.Errorf("cloud vm: %+v", vm)
	}
	ct := byName["debian/13/cloud"]
	if !ct.Usable || ct.Kind != cloud.KindContainer || ct.User != "debian" {
		t.Errorf("cloud container: %+v", ct)
	}
	plain := byName["Ubuntu noble amd64 (20261118_07:42)"]
	if plain.Usable || !strings.Contains(plain.Problem, "cloud-init") || plain.Description != "" {
		t.Errorf("default variant must be unusable: %+v", plain)
	}
	if !imgs[0].Usable || imgs[len(imgs)-1].Usable {
		t.Errorf("usable images first: %+v", imgs)
	}
}

func TestNetworks(t *testing.T) {
	var list []api.Network
	load(t, "networks.json", &list)
	nets := networks(list, nil)
	if len(nets) != 2 {
		t.Fatalf("unmanaged networks must be skipped: %+v", nets)
	}
	if nets[0].Name != "incusbr0" || nets[0].Reach != cloud.ReachPrivate || !nets[0].Usable || nets[0].FreeIPs != cloud.UnknownFreeIPs {
		t.Errorf("incusbr0: %+v", nets[0])
	}
	if nets[1].Name != "isolated" || nets[1].Usable || nets[1].Problem == "" {
		t.Errorf("isolated: %+v", nets[1])
	}
}

func TestQuota(t *testing.T) {
	var state api.ProjectState
	load(t, "project_state.json", &state)
	q := quota(&state)
	if q.CPU.Unlimited || q.CPU.Max != 8 || q.CPU.Used != 2 {
		t.Errorf("cpu: %+v", q.CPU)
	}
	if q.MemoryMB.Unlimited || q.MemoryMB.Max != 16384 || q.MemoryMB.Used != 4096 {
		t.Errorf("memory: %+v", q.MemoryMB)
	}
	if q.VMs.Unlimited || q.VMs.Max != 6 || q.VMs.Used != 1 {
		t.Errorf("instances: %+v", q.VMs)
	}
	if u := quota(&api.ProjectState{Resources: map[string]api.ProjectStateResource{"cpu": {Limit: -1, Usage: 3}}}); !u.CPU.Unlimited || u.CPU.Used != 3 || !u.MemoryMB.Unlimited {
		t.Errorf("unlimited: %+v", u)
	}
}

func TestMachineRunning(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	m := machine(inst, "acme", nil, initUnknown)
	if m.Status != cloud.StatusRunning || m.Progress.Current != cloud.StageRunning || m.Progress.Failed {
		t.Fatalf("%s %+v", m.Status, m.Progress)
	}
	if m.CPU != 2 || m.MemoryMB != 4096 || m.User != "ubuntu" || m.Image != "Ubuntu noble amd64 (20261128_07:42) cloud" || m.Owner != "acme" || !m.Mine {
		t.Errorf("%+v", m)
	}
	if len(m.Addresses) != 2 || m.Addresses[0].IP != "10.190.0.140" || m.Addresses[0].Network != "incusbr0" {
		t.Errorf("addresses: %+v", m.Addresses)
	}
	if m.Access.Command != "ssh ubuntu@10.190.0.140" || !m.Access.Ready || m.Access.Reach != cloud.ReachPrivate {
		t.Errorf("access: %+v", m.Access)
	}
	if m.Progress.Stages[cloud.StageBooting].At == nil {
		t.Error("booting stamp from started_at")
	}
}

func TestMachineStates(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)

	booting := inst
	booting.State = &api.InstanceState{Status: "Running", StartedAt: time.Now(), Network: map[string]api.InstanceStateNetwork{
		"eth0": {Addresses: []api.InstanceStateNetworkAddress{{Family: "inet6", Address: "fe80::1", Scope: "link"}}},
	}}
	if m := machine(booting, "acme", nil, initUnknown); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting {
		t.Errorf("no global address yet: %s %d", m.Status, m.Progress.Current)
	}

	creating := inst
	creating.Status = "Stopped"
	creating.State = nil
	if m := machine(creating, "acme", &pendingState{since: time.Now(), creating: true}, initUnknown); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StagePreparing {
		t.Errorf("creating: %s %d", m.Status, m.Progress.Current)
	}
	if m := machine(creating, "acme", nil, initUnknown); m.Status != cloud.StatusStopped {
		t.Errorf("stopped: %s", m.Status)
	}
	if m := machine(creating, "acme", &pendingState{since: time.Now(), createErr: "Failed creating instance from image"}, initUnknown); m.Status != cloud.StatusFailed || !m.Progress.Failed {
		t.Errorf("failed create: %s %+v", m.Status, m.Progress)
	}
	if m := machine(creating, "acme", &pendingState{since: time.Now(), createErr: "boom"}, initUnknown); !strings.Contains(m.Problem, "Creating the machine failed: boom") {
		t.Errorf("create problem: %q", m.Problem)
	}
	running := inst
	if m := machine(running, "acme", &pendingState{since: time.Now(), actionErr: "Deleting failed: stop timed out"}, initDone); m.Status != cloud.StatusRunning || m.Problem != "Deleting failed: stop timed out" {
		t.Errorf("failed delete keeps the real status: %s %q", m.Status, m.Problem)
	}
	if m := machine(inst, "acme", &pendingState{since: time.Now(), deleting: true}, initUnknown); m.Status != cloud.StatusDeleting {
		t.Errorf("deleting: %s", m.Status)
	}
	p := pendingMachine("api-3", "acme", &pendingState{since: time.Now(), creating: true})
	if p.Name != "api-3" || p.Status != cloud.StatusStarting || len(p.Addresses) != 0 {
		t.Errorf("pending: %+v", p)
	}
}

func TestParseMemory(t *testing.T) {
	cases := map[string]int{"4096MiB": 4096, "2GiB": 2048, "1.5GiB": 1536, "2GB": 1907, "1073741824": 1024, "": 0, "lots": 0}
	for in, want := range cases {
		if got := parseMemoryMB(in); got != want {
			t.Errorf("parseMemoryMB(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestCloudInit(t *testing.T) {
	key := `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKey me "quoted" #not-a-comment`
	out, err := cloudInit("ubuntu", key, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "#cloud-config\n") {
		t.Fatalf("missing header: %q", out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(out, "#cloud-config\n")), &doc); err != nil {
		t.Fatalf("body must be JSON (valid YAML): %v", err)
	}
	keys := doc["ssh_authorized_keys"].([]any)
	if len(keys) != 1 || keys[0] != key {
		t.Errorf("key: %v", keys)
	}
	if doc["users"] == nil || doc["disable_root"] != nil {
		t.Errorf("default user expected: %v", doc)
	}
	root, _ := cloudInit("root", key, false)
	if !strings.Contains(root, `"disable_root":false`) {
		t.Errorf("root login needs disable_root false: %s", root)
	}
}

func TestInstancesPost(t *testing.T) {
	img := cloud.Image{ID: "a1b2c3", User: "ubuntu", Kind: cloud.KindVM, Usable: true}
	size, _ := cloud.SizeByID("m")
	req, err := instancesPost(cloud.Spec{Name: "web-2", NetworkID: "incusbr0"}, img, typeVM, size, "ssh-ed25519 AAAA me", "default")
	if err != nil {
		t.Fatal(err)
	}
	if req.Name != "web-2" || req.Type != api.InstanceTypeVM || !req.Start || req.Source.Fingerprint != "a1b2c3" || req.Source.Type != "image" {
		t.Errorf("%+v", req)
	}
	if req.Config["limits.cpu"] != "2" || req.Config["limits.memory"] != "4096MiB" || req.Config[loginKey] != "ubuntu" || !strings.HasPrefix(req.Config[userDataKey], "#cloud-config") {
		t.Errorf("config: %+v", req.Config)
	}
	if req.Devices["eth0"]["network"] != "incusbr0" || req.Devices["eth0"]["type"] != "nic" {
		t.Errorf("devices: %+v", req.Devices)
	}
	ct, _ := instancesPost(cloud.Spec{Name: "c"}, img, "container", size, "k", "default")
	if ct.Type != api.InstanceTypeContainer {
		t.Errorf("container type: %s", ct.Type)
	}
}

func TestNetworksAsRestrictedClient(t *testing.T) {
	list := []api.Network{{Name: "incusbr0", Type: "bridge", Managed: true, NetworkPut: api.NetworkPut{Config: map[string]string{}}}}
	if !needsState(list[0]) {
		t.Fatal("an empty config must trigger a state lookup")
	}
	if nets := networks(list, nil); nets[0].Usable {
		t.Errorf("without state the subnet is unknown: %+v", nets[0])
	}
	states := map[string]*api.NetworkState{"incusbr0": {Addresses: []api.NetworkStateAddress{
		{Family: "inet6", Address: "fe80::1", Netmask: "64", Scope: "link"},
		{Family: "inet6", Address: "fd42:1:2:3::1", Netmask: "64", Scope: "global"},
		{Family: "inet", Address: "10.190.0.1", Netmask: "24", Scope: "global"},
	}}}
	nets := networks(list, states)
	if !nets[0].Usable || nets[0].Reach != cloud.ReachPrivate {
		t.Errorf("reach from state: %+v", nets[0])
	}
}

func TestCloudInitGatesRunning(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	if m := machine(inst, "acme", nil, initRunning); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting || m.Access.Ready {
		t.Errorf("cloud-init still running: %s %d ready=%v", m.Status, m.Progress.Current, m.Access.Ready)
	}
	if m := machine(inst, "acme", nil, initDone); m.Status != cloud.StatusRunning {
		t.Errorf("cloud-init done: %s", m.Status)
	}
	if m := machine(inst, "acme", nil, initError); m.Status != cloud.StatusFailed || !m.Progress.Failed || !strings.Contains(m.Problem, "cloud-init") {
		t.Errorf("cloud-init error: %s %+v", m.Status, m.Progress)
	}
	if m := machine(inst, "acme", nil, initTimeout); m.Status != cloud.StatusFailed || !strings.Contains(m.Problem, "20 minutes") {
		t.Errorf("cloud-init timeout: %s %q", m.Status, m.Problem)
	}
}

func TestParseCloudInitStatus(t *testing.T) {
	cases := map[string]string{
		"status: done\n":                          initDone,
		"\nstatus: running\n":                     initRunning,
		"status: error\nextended_status: error\n": initError,
		"status: degraded done\n":                 initUnknown,
		"status: disabled\n":                      initRunning,
		"cloud-init: command not found":           initUnknown,
	}
	for in, want := range cases {
		if got := parseCloudInitStatus(in); got != want {
			t.Errorf("parse(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWaitResult(t *testing.T) {
	cases := []struct {
		out   string
		code  int
		state string
		final bool
	}{
		{"......\nstatus: done\n", 0, initDone, true},
		{"...status: done\n", 0, initDone, true},
		{"\nstatus: done\n", 2, initDone, true},
		{"\nstatus: error\n", 1, initError, true},
		{"status: disabled\n", 0, initRunning, false},
		{"", -1, initRunning, false},
		{"sh: cloud-init: not found", 127, initRunning, false},
	}
	for _, c := range cases {
		state, final := waitResult(c.out, c.code)
		if state != c.state || final != c.final {
			t.Errorf("waitResult(%q, %d) = %q %v, want %q %v", c.out, c.code, state, final, c.state, c.final)
		}
	}
}

func TestFirstBootRestartStaysBooting(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	inst.Status = "Stopped"
	inst.State = nil
	if m := machine(inst, "acme", nil, initRunning); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting {
		t.Errorf("restart during first boot: %s %d", m.Status, m.Progress.Current)
	}
	if m := machine(inst, "acme", nil, initDone); m.Status != cloud.StatusStopped {
		t.Errorf("stopped after boot finished: %s", m.Status)
	}
}

func TestPowerPending(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	if m := machine(inst, "acme", &pendingState{since: time.Now(), stopping: true}, initDone); m.Status != cloud.StatusStopping || m.Access.Ready {
		t.Errorf("stopping: %s ready=%v", m.Status, m.Access.Ready)
	}
	stopped := inst
	stopped.Status = "Stopped"
	stopped.State = nil
	if m := machine(stopped, "acme", nil, initDone); m.Status != cloud.StatusStopped || !strings.Contains(m.Access.Hint, "Start it") {
		t.Errorf("stopped: %s %q", m.Status, m.Access.Hint)
	}
	if m := machine(stopped, "acme", &pendingState{since: time.Now(), starting: true}, initDone); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting {
		t.Errorf("starting: %s %d", m.Status, m.Progress.Current)
	}
	if m := machine(inst, "acme", &pendingState{since: time.Now(), actionErr: "Stopping failed: timeout"}, initDone); m.Problem != "Stopping failed: timeout" || m.Status != cloud.StatusRunning {
		t.Errorf("failed stop: %s %q", m.Status, m.Problem)
	}
}

func TestImageLimitsByStorage(t *testing.T) {
	if l := imageLimits(cloud.KindVM, storage{pool: "default", driver: "dir"}); !l.DiskResizable || l.MinDiskMB != 10240 {
		t.Errorf("vm on dir: %+v", l)
	}
	if l := imageLimits(cloud.KindContainer, storage{pool: "default", driver: "dir"}); l.DiskResizable || !strings.Contains(l.DiskNote, "dir driver") {
		t.Errorf("container on dir: %+v", l)
	}
	if l := imageLimits(cloud.KindContainer, storage{pool: "fast", driver: "zfs"}); !l.DiskResizable {
		t.Errorf("container on zfs: %+v", l)
	}
	if l := imageLimits(cloud.KindVM, storage{}); l.DiskResizable || l.DiskNote == "" {
		t.Errorf("unknown pool: %+v", l)
	}
}

func TestCustomDiskDevice(t *testing.T) {
	img := cloud.Image{ID: "f", User: "ubuntu", Kind: cloud.KindVM, Usable: true}
	size := cloud.Size{ID: cloud.CustomSizeID, CPU: 3, MemoryMB: 1536, DiskMB: 20480}
	req, err := instancesPost(cloud.Spec{Name: "big", NetworkID: "incusbr0"}, img, typeVM, size, "k", "default")
	if err != nil {
		t.Fatal(err)
	}
	root := req.Devices["root"]
	if root["size"] != "20480MiB" || root["pool"] != "default" || root["path"] != "/" || root["type"] != "disk" {
		t.Errorf("root: %+v", root)
	}
	if req.Config["limits.cpu"] != "3" || req.Config["limits.memory"] != "1536MiB" {
		t.Errorf("limits: %+v", req.Config)
	}
	plain, _ := instancesPost(cloud.Spec{Name: "p", NetworkID: "incusbr0"}, img, typeVM, cloud.Size{CPU: 1, MemoryMB: 1024}, "k", "default")
	if _, ok := plain.Devices["root"]; ok {
		t.Error("without a disk size the profile's root disk applies")
	}
}

func TestMachineDisk(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	inst.ExpandedDevices["root"]["size"] = "20GiB"
	if m := machine(inst, "acme", nil, initDone); m.DiskMB != 20480 {
		t.Errorf("disk: %d", m.DiskMB)
	}
}

func TestDisksOf(t *testing.T) {
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	inst.ExpandedDevices["root"]["size"] = "15GiB"
	inst.Devices["data-1"] = map[string]string{"type": "disk", "pool": "default", "source": "web-2-data-1"}
	inst.Devices["data-2"] = map[string]string{"type": "disk", "pool": "default", "source": "web-2-data-2"}
	inst.Devices["shared"] = map[string]string{"type": "disk", "pool": "default", "source": "team", "path": "/srv"}
	inst.Config[diskKeyPrefix+"data-1"] = "2048"
	inst.Config[diskKeyPrefix+"data-2"] = "4096"
	ds := disksOf(inst.Instance)
	if len(ds) != 4 {
		t.Fatalf("root, two data disks and someone else's volume: %+v", ds)
	}
	if ds[3].ID != "shared" || !ds[3].Kept || ds[3].Removable {
		t.Errorf("a volume Lodger didn't make is shown as kept and can't be removed here: %+v", ds[3])
	}
	vols := lodgerVolumes(inst.Instance)
	if len(vols) != 2 {
		t.Errorf("only Lodger's own volumes are deleted with the machine: %+v", vols)
	}
	for _, v := range vols {
		if v.pool != "default" || !strings.HasPrefix(v.name, "web-2-data-") {
			t.Errorf("volume %+v", v)
		}
	}
	if !ds[0].Root || ds[0].SizeMB != 15360 || ds[0].Removable {
		t.Errorf("root: %+v", ds[0])
	}
	if ds[1].ID != "data-1" || ds[1].SizeMB != 2048 || !ds[1].Removable || !strings.HasSuffix(ds[1].Device, "incus_data-1") {
		t.Errorf("data-1: %+v", ds[1])
	}
	if next := nextDataDisk(inst.Instance); next != "data-3" {
		t.Errorf("next: %s", next)
	}

	ct := inst
	ct.Type = "container"
	ct.Devices = map[string]map[string]string{"data-1": {"type": "disk", "pool": "default", "source": "c-data-1", "path": "/mnt/data-1"}}
	ct.Config = map[string]string{diskKeyPrefix + "data-1": "1024", diskKeyPrefix + "data-1.enforced": "false"}
	cds := disksOf(ct.Instance)
	if cds[1].Device != "/mnt/data-1" || !strings.Contains(cds[1].Note, "can't enforce") {
		t.Errorf("container disk: %+v", cds[1])
	}
}

func TestDiskQuotaAndBusy(t *testing.T) {
	q := quota(&api.ProjectState{Resources: map[string]api.ProjectStateResource{"disk": {Limit: 50 << 30, Usage: 10 << 30}}})
	if q.DiskMB.Unlimited || q.DiskMB.Max != 51200 || q.DiskMB.Used != 10240 {
		t.Errorf("disk quota: %+v", q.DiskMB)
	}
	if u := quota(&api.ProjectState{}); !u.DiskMB.Unlimited {
		t.Errorf("no disk limit: %+v", u.DiskMB)
	}
	var inst api.InstanceFull
	load(t, "instance_running.json", &inst)
	if m := machine(inst, "acme", &pendingState{since: time.Now(), disking: true}, initDone); m.Busy == "" || m.Status != cloud.StatusRunning {
		t.Errorf("busy: %s %q", m.Status, m.Busy)
	}
}

func TestRestorePointsOf(t *testing.T) {
	older := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	got := restorePointsOf([]api.InstanceSnapshot{
		{Name: "web-1/after", CreatedAt: newer},
		{Name: "before", CreatedAt: older},
	})
	if len(got) != 2 || got[0].ID != "before" || got[1].ID != "after" || got[1].Name != "after" || !got[0].Created.Equal(older) {
		t.Errorf("snapshots become restore points, oldest first, without the instance prefix: %+v", got)
	}
	if got := restorePointsOf(nil); got == nil || len(got) != 0 {
		t.Errorf("no snapshots is an empty list, not null: %#v", got)
	}
}

func TestRestoreKeepsTheSize(t *testing.T) {
	now := map[string]string{"limits.cpu": "2", "limits.memory": "1536MiB", "user.x": "1"}
	restored := map[string]string{"limits.cpu": "1", "limits.memory": "1024MiB", "user.x": "0"}
	cfg, changed := withSize(restored, sizeOf(now))
	if !changed || cfg["limits.cpu"] != "2" || cfg["limits.memory"] != "1536MiB" || cfg["user.x"] != "0" {
		t.Errorf("CPU and memory come back to what they were before the restore, the rest is restored: %v %v", cfg, changed)
	}
	if restored["limits.cpu"] != "1" {
		t.Error("the input map is not changed")
	}
	if _, changed := withSize(now, sizeOf(now)); changed {
		t.Error("same size, nothing to update")
	}
	cfg, changed = withSize(map[string]string{"limits.cpu": "4"}, sizeOf(map[string]string{}))
	if !changed || cfg["limits.cpu"] != "" {
		t.Errorf("a limit that wasn't there before the restore goes again: %v", cfg)
	}
}

func TestSameDevices(t *testing.T) {
	a := map[string]map[string]string{"root": {"type": "disk", "path": "/"}, "data-1": {"type": "disk", "source": "web-1-data-1"}}
	b := map[string]map[string]string{"root": {"type": "disk", "path": "/"}, "data-1": {"type": "disk", "source": "web-1-data-1"}}
	if !sameDevices(a, b) {
		t.Error("equal devices")
	}
	delete(b, "data-1")
	if sameDevices(a, b) {
		t.Error("a disk added since the restore point makes them differ")
	}
}

func TestSnapshotsBlocked(t *testing.T) {
	cases := []struct {
		cfg  map[string]string
		want bool
	}{
		{map[string]string{}, false},
		{map[string]string{"restricted": "true"}, true},
		{map[string]string{"restricted": "true", "restricted.snapshots": "block"}, true},
		{map[string]string{"restricted": "true", "restricted.snapshots": "allow"}, false},
		{map[string]string{"restricted": "false", "restricted.snapshots": "block"}, false},
	}
	for _, c := range cases {
		if got := snapshotsBlocked(c.cfg); got != c.want {
			t.Errorf("snapshotsBlocked(%v) = %v, want %v", c.cfg, got, c.want)
		}
	}
}

func TestSizeConfig(t *testing.T) {
	cfg := sizeConfig(cloud.Size{CPU: 2, MemoryMB: 1536})
	if cfg["limits.cpu"] != "2" || cfg["limits.memory"] != "1536MiB" {
		t.Errorf("%v", cfg)
	}
	if parseMemoryMB(cfg["limits.memory"]) != 1536 {
		t.Error("Lodger reads back what it writes")
	}
}

func TestSavedImage(t *testing.T) {
	list := []api.Image{{
		Fingerprint: "abc123",
		Type:        "container",
		Size:        212 << 20,
		Aliases:     []api.ImageAlias{{Name: "golden"}},
		ImagePut:    api.ImagePut{Properties: map[string]string{"description": "golden", savedFromProperty: "web-1", "variant": "cloud", "os": "Debian"}},
	}}
	got := images(list, storage{pool: "default", driver: "dir"})
	if len(got) != 1 || got[0].Name != "golden" || got[0].Description != "Saved from web-1" || !got[0].Deletable || got[0].SizeMB != 212 {
		t.Errorf("%+v", got)
	}
}

func TestFreshMachineIDForSavedImages(t *testing.T) {
	spec := cloud.Spec{Name: "web-2", NetworkID: "incusbr0"}
	size := cloud.Size{CPU: 1, MemoryMB: 1024}
	saved := cloud.Image{ID: "abc", User: "debian", SavedFrom: "web-1"}
	official := cloud.Image{ID: "def", User: "debian"}

	ct, err := instancesPost(spec, saved, "container", size, "ssh-ed25519 AAAA k", "default")
	if err != nil {
		t.Fatal(err)
	}
	if ct.Start || strings.Contains(ct.Config[userDataKey], "machine-id") {
		t.Errorf("a container from a saved image is created stopped, so Lodger can clear its machine ID before the first boot: start=%v", ct.Start)
	}
	vm, _ := instancesPost(spec, saved, typeVM, size, "ssh-ed25519 AAAA k", "default")
	if !vm.Start || !strings.Contains(vm.Config[userDataKey], `"bootcmd":[["cloud-init-per","instance","lodger-machine-id"`) {
		t.Errorf("a VM from a saved image resets its machine ID once through cloud-init: start=%v %s", vm.Start, vm.Config[userDataKey])
	}
	var nc map[string]any
	if err := json.Unmarshal([]byte(vm.Config[networkKey]), &nc); err != nil || !strings.Contains(vm.Config[networkKey], `"dhcp-identifier":"mac"`) {
		t.Errorf("a VM from a saved image asks DHCP by MAC, because its first boot still has the copied machine ID: %v %s", err, vm.Config[networkKey])
	}
	if _, ok := ct.Config[networkKey]; ok {
		t.Error("a container gets a clean machine ID before it boots, so it keeps the default network config")
	}
	for _, typ := range []string{"container", typeVM} {
		p, _ := instancesPost(spec, official, typ, size, "ssh-ed25519 AAAA k", "default")
		if _, ok := p.Config[networkKey]; !p.Start || strings.Contains(p.Config[userDataKey], "machine-id") || ok {
			t.Errorf("%s from an official image is left as it was", typ)
		}
	}
}

func TestPendingImages(t *testing.T) {
	now := time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)
	imports := map[string]*importState{
		"rocky":  {alias: "images.linuxcontainers.org/rockylinux/9/cloud", kind: cloud.KindVM, since: now},
		"broken": {alias: "images.linuxcontainers.org/nope", kind: cloud.KindContainer, err: "not found", since: now.Add(-time.Minute)},
		"old":    {alias: "x", kind: cloud.KindContainer, err: "gone", since: now.Add(-time.Hour)},
	}
	got := pendingImages(imports, now)
	if len(got) != 2 || got[0].Name != "broken" || got[1].Name != "rocky" {
		t.Fatalf("%+v", got)
	}
	if got[1].Usable || got[1].Deletable || !strings.Contains(got[1].Problem, "downloading") || got[1].Kind != cloud.KindVM {
		t.Errorf("downloading: %+v", got[1])
	}
	if !got[0].Deletable || !strings.Contains(got[0].Problem, "not found") {
		t.Errorf("a failed import can be dismissed: %+v", got[0])
	}
}

func TestDefaultUsersOnTheImageServer(t *testing.T) {
	want := map[string]string{
		"Ubuntu": "ubuntu", "Debian": "debian", "Fedora": "fedora", "Almalinux": "almalinux",
		"Rockylinux": "cloud-user", "Centos": "cloud-user", "Opensuse": "sles", "Archlinux": "arch", "Alpine": "alpine",
		"Something else": "root",
	}
	for os, user := range want {
		if got := defaultUser(os); got != user {
			t.Errorf("defaultUser(%q) = %q, want %q (read from cloud.cfg in the images.linuxcontainers.org cloud images)", os, got, user)
		}
	}
}

func TestCloudInitUnlocksTheLoginUserForKeys(t *testing.T) {
	out, err := cloudInit("cloud-user", "ssh-ed25519 AAAA k", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"usermod -p '*'`) && !strings.Contains(out, `usermod -p '*'`) {
		t.Errorf("a locked login user gets '*' instead of '!', so sshd without PAM accepts the key: %s", out)
	}
	if !strings.Contains(out, `,"sh","cloud-user"]`) {
		t.Errorf("the user is passed as an argument, not pasted into the script: %s", out)
	}
	root, _ := cloudInit("", "k", false)
	if !strings.Contains(root, `,"sh","root"]`) {
		t.Errorf("no user means root: %s", root)
	}
}
