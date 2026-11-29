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
	got := images(res, map[int]vmConfig{9000: cfg(t, templateConfig), 100: cfg(t, templateConfig), 200: cfg(t, templateConfig)}, "acme")
	if len(got) != 1 || got[0].ID != "9000" {
		t.Errorf("images = %+v", got)
	}
}

func TestEmptyListsAreNotNull(t *testing.T) {
	for name, v := range map[string]any{
		"images":    images(nil, nil, "acme"),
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

func TestAddressFromIPAMWithoutAgent(t *testing.T) {
	now := time.Unix(1795995000, 0)
	entries := []ipamEntry{
		{IP: "10.20.0.150", MAC: "BC:24:11:00:00:01", VMID: 100, VNet: "tenant"},
		{IP: "10.20.0.151", MAC: "BC:24:11:00:00:02", VMID: 101, VNet: "tenant"},
		{IP: "10.20.0.1", VNet: "tenant"},
	}
	noAgent := cfg(t, `{"cores":1,"memory":"1024","ciuser":"debian","net0":"virtio=bc:24:11:00:00:01,bridge=tenant"}`)
	if mac := macOf(noAgent); mac != "bc:24:11:00:00:01" {
		t.Fatalf("macOf = %q", mac)
	}
	ipam := ipamAddresses(entries, 100, macOf(noAgent))
	if len(ipam) != 1 || ipam[0].IP != "10.20.0.150" || ipam[0].Network != "tenant" {
		t.Fatalf("ipam = %+v", ipam)
	}

	r := resource{Type: "qemu", VMID: 100, Name: "web", Pool: "acme", Status: "running", Uptime: 30}
	m := machine(r, observed{cfg: noAgent, ipam: ipam}, "acme", nil, now)
	if m.Status != cloud.StatusRunning || m.Access.Command != "ssh debian@10.20.0.150" || m.Problem != "" {
		t.Errorf("no agent, IPAM address = %s %q %q", m.Status, m.Access.Command, m.Problem)
	}
	if !strings.HasPrefix(m.Access.Hint, firstBootCaution) {
		t.Errorf("a guessed boot should carry the first-boot caution: %q", m.Access.Hint)
	}

	withAgent := cfg(t, `{"agent":"1","cores":1,"memory":"1024","ciuser":"debian","net0":"virtio=BC:24:11:00:00:01,bridge=tenant"}`)
	if m := machine(r, observed{cfg: withAgent, ipam: ipam}, "acme", nil, now); m.Status != cloud.StatusStarting {
		t.Errorf("an agent that may still come up is waited for at first: %s", m.Status)
	}
	r.Uptime = int64((agentGrace + time.Second).Seconds())
	if m := machine(r, observed{cfg: withAgent, ipam: ipam}, "acme", nil, now); m.Status != cloud.StatusRunning || m.Access.Command == "" {
		t.Errorf("after the grace period the IPAM address is used: %s", m.Status)
	}

	r.Uptime = 30
	if m := machine(r, observed{cfg: noAgent}, "acme", nil, now); m.Status != cloud.StatusRunning || m.Problem == "" || m.Access.Command != "" {
		t.Errorf("no agent and no IPAM should say why there's no command: %s %q", m.Status, m.Problem)
	}
}

func TestRestorePoints(t *testing.T) {
	var snaps []snapshot
	json.Unmarshal([]byte(`[{"description":"before-upgrade","name":"lodger20261129T224100","snaptime":1795992060,"vmstate":0},{"description":"","name":"manual","snaptime":1795992000},{"description":"You are here!","name":"current","parent":"manual","running":1}]`), &snaps)
	rps := restorePointsOf(snaps)
	if len(rps) != 2 || rps[0].ID != "manual" || rps[0].Name != "manual" || rps[1].Name != "before-upgrade" || rps[1].ID != "lodger20261129T224100" {
		t.Errorf("restore points = %+v", rps)
	}
	at := time.Date(2026, 11, 29, 22, 41, 0, 0, time.UTC)
	first := snapshotName(at, nil)
	if first != "lodger20261129T224100" {
		t.Errorf("snapshotName = %q", first)
	}
	if second := snapshotName(at, []cloud.RestorePoint{{ID: first}}); second != first+"_2" {
		t.Errorf("a taken name gets a suffix: %q", second)
	}
	r := resource{Type: "qemu", VMID: 100, Status: "stopped"}
	m := machine(r, observed{cfg: cfg(t, templateConfig), snapshots: snaps}, "acme", nil, time.Now())
	if len(m.RestorePoints) != 2 || !m.RestorePointsAll || m.RestorePointsOff != "" {
		t.Errorf("machine restore points = %+v all=%v off=%q", m.RestorePoints, m.RestorePointsAll, m.RestorePointsOff)
	}
	raw := cfg(t, `{"boot":"order=scsi0","scsi0":"local:100/vm-100-disk-0.raw,size=3G"}`)
	if snapshotsOff(raw) == "" || snapshotsOff(cfg(t, templateConfig)) != "" {
		t.Error("snapshotsOff should only switch off restore points for raw disks")
	}
}

func TestDiskChanges(t *testing.T) {
	c := cfg(t, `{"boot":"order=scsi0","scsi0":"local:100/vm-100-disk-0.qcow2,size=3G","scsi1":"local:100/vm-100-disk-1.qcow2,size=2G","ide2":"local:100/vm-100-cloudinit.qcow2,media=cdrom","unused0":"local:100/vm-100-disk-2.qcow2"}`)
	d := disksOf(c)
	if len(d) != 2 || d[0].Removable || !d[1].Removable || d[1].Name != "Data disk 1" {
		t.Errorf("disks = %+v", d)
	}
	if nextDataDisk(c) != "scsi2" {
		t.Errorf("nextDataDisk = %q", nextDataDisk(c))
	}
	if unusedKeyFor(c, "local:100/vm-100-disk-2.qcow2") != "unused0" || unusedKeyFor(c, "local:100/vm-100-disk-1.qcow2") != "" {
		t.Error("unusedKeyFor")
	}
	if !usesVolume(c, "local:100/vm-100-disk-1.qcow2") || usesVolume(c, "local:100/vm-100-disk-2.qcow2") {
		t.Error("usesVolume should only count attached disks")
	}
	snap := cfg(t, `{"boot":"order=scsi0","scsi0":"local:100/vm-100-disk-0.qcow2,size=3G","scsi1":"local:100/vm-100-disk-1.qcow2,size=2G"}`)
	if !sameDisks(c, snap) {
		t.Error("the same disks with other options are the same")
	}
	fewer := cfg(t, `{"boot":"order=scsi0","scsi0":"local:100/vm-100-disk-0.qcow2,size=3G"}`)
	if sameDisks(c, fewer) {
		t.Error("a removed disk makes them differ")
	}
	if diskSpec("local", "dir", 10) != "local:10,format=qcow2" || diskSpec("local-lvm", "lvmthin", 10) != "local-lvm:10" {
		t.Error("diskSpec")
	}
}

func TestSavedImages(t *testing.T) {
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	note := savedNote("web", at)
	if from, ok := savedFrom(note); !ok || from != "web" {
		t.Errorf("savedFrom(%q) = %q, %v", note, from, ok)
	}
	if _, ok := savedFrom("Created with Lodger from debian-13 (template 9000) on 2026-11-30T09:00:00Z"); ok {
		t.Error("a machine's note isn't a saved image")
	}
	saved := cfg(t, `{"boot":"order=scsi0","scsi0":"local:102/base-102-disk-0.qcow2,size=3G","ide2":"local:102/vm-102-cloudinit.qcow2,media=cdrom","ciuser":"debian","description":"`+note+`","template":1}`)
	res := []resource{
		{Type: "qemu", VMID: 9000, Name: "debian-13", Template: 1, Pool: "templates"},
		{Type: "qemu", VMID: 102, Name: "web-image", Template: 1, Pool: "acme"},
		{Type: "qemu", VMID: 103, Name: "other-image", Template: 1, Pool: "other"},
	}
	got := images(res, map[int]vmConfig{9000: cfg(t, templateConfig), 102: saved, 103: saved}, "acme")
	byID := map[string]cloud.Image{}
	for _, img := range got {
		byID[img.ID] = img
	}
	if byID["9000"].Deletable || byID["9000"].SavedFrom != "" {
		t.Errorf("the provider's template isn't ours to delete: %+v", byID["9000"])
	}
	if !byID["102"].Deletable || byID["102"].SavedFrom != "web" || !byID["102"].Usable {
		t.Errorf("an image saved in our pool can be deleted: %+v", byID["102"])
	}
	if byID["103"].Deletable {
		t.Errorf("an image saved in another pool isn't ours: %+v", byID["103"])
	}
	c := cfg(t, `{"boot":"order=scsi0","scsi0":"local:100/vm-100-disk-0.qcow2,size=3G","scsi1":"local:100/vm-100-disk-1.qcow2,size=2G","scsi2":"local:100/vm-100-disk-2.qcow2,size=1G","ide2":"local:100/vm-100-cloudinit.qcow2,media=cdrom"}`)
	if d := dataDisks(c); len(d) != 2 || d[0] != "scsi1" || d[1] != "scsi2" {
		t.Errorf("dataDisks = %v", d)
	}
}
