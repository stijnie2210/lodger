package proxmox

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
)

const templateConfig = `{"agent":"enabled=1","boot":"order=scsi0","cicustom":"vendor=local:snippets/lodger-vendor.yaml","ciuser":"debian","cores":1,"cpu":"host","description":"Debian 13 (trixie) cloud image with cloud-init","ide2":"local:9000/vm-9000-cloudinit.qcow2,media=cdrom","memory":"1024","meta":"creation-qemu=11.1.3,ctime=1795991394,rtime=1795991394385","name":"debian-13","net0":"virtio=BC:24:11:ED:EB:E8,bridge=tenant","ostype":"l26","scsi0":"local:9000/base-9000-disk-0.qcow2,size=3G","scsihw":"virtio-scsi-pci","template":1}`

func cfg(t *testing.T, raw string) vmConfig {
	t.Helper()
	var c vmConfig
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestImageFromTemplate(t *testing.T) {
	r := resource{Type: "qemu", VMID: 9000, Name: "debian-13", Node: "pve9", Template: 1, MaxDisk: 3 << 30}
	img := image(r, cfg(t, templateConfig))
	if img.ID != "9000" || img.User != "debian" || img.CPU != 1 || img.MemoryMB != 1024 || !img.Usable || img.SizeMB != 3072 {
		t.Errorf("image = %+v", img)
	}
	if img.Limits.MinDiskMB != 3072 || !img.Limits.DiskResizable {
		t.Errorf("limits = %+v", img.Limits)
	}
	if img.Description != "Debian 13 (trixie) cloud image with cloud-init" {
		t.Errorf("description = %q", img.Description)
	}

	noInit := cfg(t, `{"boot":"order=scsi0","scsi0":"local:9001/base-9001-disk-0.qcow2,size=8G","memory":2048,"cores":2,"sockets":2}`)
	img = image(resource{Type: "qemu", VMID: 9001, Template: 1}, noInit)
	if img.Usable || img.Problem == "" || img.CPU != 4 || img.Name != "Template 9001" {
		t.Errorf("a template without cloud-init should be struck through: %+v", img)
	}
}

func TestImagesOnlyTemplates(t *testing.T) {
	res := []resource{
		{Type: "qemu", VMID: 9000, Name: "debian-13", Template: 1},
		{Type: "qemu", VMID: 100, Name: "web", Template: 0},
		{Type: "lxc", VMID: 200, Name: "ct", Template: 1},
	}
	got := images(res, map[int]vmConfig{9000: cfg(t, templateConfig), 100: cfg(t, templateConfig), 200: cfg(t, templateConfig)})
	if len(got) != 1 || got[0].ID != "9000" {
		t.Errorf("images = %+v", got)
	}
}

func TestEmptyListsAreNotNull(t *testing.T) {
	for name, v := range map[string]any{
		"images":    images(nil, nil),
		"addresses": addresses(nil, ""),
		"disks":     disksOf(vmConfig{}),
		"pending":   pendingMachine(101, "acme", &pendingState{creating: true, name: "db"}),
	} {
		b, _ := json.Marshal(v)
		if string(b) == "null" || strings.Contains(string(b), ":null") {
			t.Errorf("%s marshals with null: %s", name, b)
		}
	}
}

func TestUsageWithoutLimits(t *testing.T) {
	q := usage([]resource{{MaxCPU: 2, MaxMem: 2 << 30, MaxDisk: 10 << 30}, {MaxCPU: 1, MaxMem: 1 << 30, MaxDisk: 3 << 30}})
	if !q.CPU.Unlimited || q.CPU.Used != 3 || q.MemoryMB.Used != 3072 || q.VMs.Used != 2 || q.DiskMB.Used != 13312 {
		t.Errorf("usage = %+v", q)
	}
	if !q.CPU.Allows(64) || !q.VMs.Allows(1) {
		t.Error("without limits everything fits")
	}
}

func TestDisks(t *testing.T) {
	c := cfg(t, `{"boot":"order=scsi1;scsi0","scsi0":"local:100/vm-100-disk-1.qcow2,size=10G","scsi1":"local:100/vm-100-disk-0.qcow2,size=3G","ide2":"local:100/vm-100-cloudinit.qcow2,media=cdrom","ide0":"none,media=cdrom"}`)
	if bootDisk(c) != "scsi1" {
		t.Errorf("boot disk = %q", bootDisk(c))
	}
	d := disksOf(c)
	if len(d) != 2 || !d[0].Root || d[0].ID != "scsi1" || d[0].SizeMB != 3072 || d[1].SizeMB != 10240 {
		t.Errorf("disks = %+v", d)
	}
	for in, want := range map[string]int{"3G": 3072, "512M": 512, "1T": 1048576, "1.5G": 1536, "2097152K": 2048, "": 0} {
		if got := parseSizeMB(in); got != want {
			t.Errorf("parseSizeMB(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestNetwork(t *testing.T) {
	var subs []subnet
	json.Unmarshal([]byte(`[{"cidr":"10.20.0.0/24","gateway":"10.20.0.1","dhcp-range":[{"end-address":"10.20.0.200","start-address":"10.20.0.100"}]}]`), &subs)
	n := network("tenant", subs)
	if !n.Usable || n.Reach != cloud.ReachPrivate || n.FreeIPs != 101 {
		t.Errorf("network = %+v", n)
	}
	var static []subnet
	json.Unmarshal([]byte(`[{"cidr":"203.0.113.0/24","gateway":"203.0.113.1"}]`), &static)
	if n := network("public", static); n.Usable || n.Problem == "" {
		t.Errorf("a subnet without DHCP should be struck through: %+v", n)
	}
	if vnetOf(poolMember{Type: "network", Network: "vnet/lab/tenant"}) != "tenant" || vnetOf(poolMember{Type: "storage"}) != "" {
		t.Error("vnetOf")
	}
}

func TestAddresses(t *testing.T) {
	var ifaces []agentInterface
	json.Unmarshal([]byte(`[
		{"name":"lo","ip-addresses":[{"ip-address":"127.0.0.1","ip-address-type":"ipv4","prefix":8}]},
		{"name":"eth0","ip-addresses":[
			{"ip-address":"10.20.0.150","ip-address-type":"ipv4","prefix":24},
			{"ip-address":"fe80::be24:11ff:fe12:3456","ip-address-type":"ipv6","prefix":64},
			{"ip-address":"2001:db8:100::5","ip-address-type":"ipv6","prefix":64}]}]`), &ifaces)
	got := addresses(ifaces, "tenant")
	if len(got) != 2 || got[0].IP != "10.20.0.150" || got[0].Network != "tenant" || got[1].Version != 6 {
		t.Errorf("addresses = %+v", got)
	}
}

func TestConfigHelpers(t *testing.T) {
	if got := withBridge("virtio=BC:24:11:ED:EB:E8,bridge=tenant,firewall=1", "other"); got != "virtio=BC:24:11:ED:EB:E8,bridge=other,firewall=1" {
		t.Errorf("withBridge = %q", got)
	}
	if got := withBridge("virtio=BC:24:11:ED:EB:E8", "other"); got != "virtio=BC:24:11:ED:EB:E8,bridge=other" {
		t.Errorf("withBridge without bridge = %q", got)
	}
	if got := encodeSSHKeys("ssh-ed25519 AAAA+/= me@host"); got != "ssh-ed25519%20AAAA%2B%2F%3D%20me%40host" {
		t.Errorf("encodeSSHKeys = %q", got)
	}
	if got := createdAt(cfg(t, templateConfig)); !got.Equal(time.Unix(1795991394, 0)) {
		t.Errorf("createdAt = %v", got)
	}
	at := time.Date(2026, 11, 29, 22, 41, 21, 0, time.UTC)
	n := noteOf("something else\n" + imageNote(cloud.Image{ID: "9000", Name: "debian-13"}, at) + "\n")
	if n.image != "debian-13" || n.imageID != "9000" || !n.created.Equal(at) {
		t.Errorf("noteOf = %+v", n)
	}
	if old := noteOf("Created with Lodger from debian-13 (template 9000)"); old.image != "debian-13" || !old.created.IsZero() {
		t.Errorf("a note without a time = %+v", old)
	}
	if !agentEnabled(cfg(t, `{"agent":"1"}`)) || agentEnabled(cfg(t, `{"agent":"enabled=0"}`)) || agentEnabled(vmConfig{}) {
		t.Error("agentEnabled")
	}
}

func TestMachineStatus(t *testing.T) {
	now := time.Unix(1795995000, 0)
	running := resource{Type: "qemu", VMID: 100, Name: "web", Node: "pve9", Pool: "acme", Status: "running", Uptime: 60}
	c := cfg(t, `{"agent":"enabled=1","ciuser":"debian","cores":2,"memory":"2048","meta":"ctime=1795994900","net0":"virtio=BC:24:11:00:00:01,bridge=tenant","boot":"order=scsi0","scsi0":"local:100/vm-100-disk-0.qcow2,size=10G","description":"Created with Lodger from debian-13 (template 9000) on 2026-11-29T22:41:21Z"}`)
	var ifaces []agentInterface
	json.Unmarshal([]byte(`[{"name":"eth0","ip-addresses":[{"ip-address":"10.20.0.150","ip-address-type":"ipv4","prefix":24}]}]`), &ifaces)

	m := machine(running, observed{cfg: c, agentUp: true, interfaces: ifaces}, "acme", nil, now)
	if m.Status != cloud.StatusRunning || m.Access.Command != "ssh debian@10.20.0.150" || m.CPU != 2 || m.MemoryMB != 2048 || m.Image != "debian-13" || m.ImageID != "9000" {
		t.Errorf("running = %+v", m)
	}
	if !m.Created.Equal(time.Date(2026, 11, 29, 22, 41, 21, 0, time.UTC)) {
		t.Errorf("created = %v, want the time in Lodger's note, not the template's ctime", m.Created)
	}
	if m.Progress.Current != cloud.StageRunning || m.Progress.Stages[cloud.StageBooting].At == nil {
		t.Errorf("progress = %+v", m.Progress)
	}

	m = machine(running, observed{cfg: c}, "acme", nil, now)
	if m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting {
		t.Errorf("agent not up yet = %s", m.Status)
	}

	late := running
	late.Uptime = int64((agentDeadline + time.Minute).Seconds())
	m = machine(late, observed{cfg: c}, "acme", nil, now)
	if m.Status != cloud.StatusRunning || m.Problem == "" {
		t.Errorf("agent silent too long = %s %q", m.Status, m.Problem)
	}

	noAgent := cfg(t, `{"cores":1,"memory":"1024"}`)
	m = machine(running, observed{cfg: noAgent}, "acme", nil, now)
	if m.Status != cloud.StatusRunning || m.Problem == "" {
		t.Errorf("no agent = %s %q", m.Status, m.Problem)
	}

	stopped := running
	stopped.Status, stopped.Uptime = "stopped", 0
	if m := machine(stopped, observed{cfg: c}, "acme", nil, now); m.Status != cloud.StatusStopped {
		t.Errorf("stopped = %s", m.Status)
	}

	cloning := stopped
	cloning.Lock = "clone"
	if m := machine(cloning, observed{cfg: c}, "acme", nil, now); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StagePreparing {
		t.Errorf("locked by clone = %s %d", m.Status, m.Progress.Current)
	}

	p := &pendingState{since: now, creating: true, name: "db", image: "debian-13", imageID: "9000", user: "debian", cpu: 2, memoryMB: 2048}
	if m := machine(stopped, observed{cfg: c}, "acme", p, now); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StagePreparing {
		t.Errorf("creating = %s", m.Status)
	}
	if m := machine(stopped, observed{cfg: c}, "acme", &pendingState{createErr: "no space"}, now); m.Status != cloud.StatusFailed || !m.Progress.Failed {
		t.Errorf("create failed = %s", m.Status)
	}
	if m := machine(running, observed{cfg: c, agentUp: true, interfaces: ifaces}, "acme", &pendingState{deleting: true}, now); m.Status != cloud.StatusDeleting {
		t.Errorf("deleting = %s", m.Status)
	}
	if m := pendingMachine(101, "acme", p); m.ID != "101" || m.Name != "db" || m.Status != cloud.StatusStarting || m.Busy != "" || m.Image != "debian-13" || m.User != "debian" || m.MemoryMB != 2048 {
		t.Errorf("pending = %+v", m)
	}
}
