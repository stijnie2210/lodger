package incus

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lxc/incus/v6/shared/api"

	"github.com/stijnie2210/lodger/internal/cloud"
)

const (
	loginKey    = "user.lodger.login"
	userDataKey = "cloud-init.user-data"
	networkKey  = "cloud-init.network-config"
	typeVM      = "virtual-machine"
)

var defaultUsers = map[string]string{
	"ubuntu":      "ubuntu",
	"debian":      "debian",
	"fedora":      "fedora",
	"rockylinux":  "cloud-user",
	"almalinux":   "almalinux",
	"centos":      "cloud-user",
	"alpinelinux": "alpine",
	"alpine":      "alpine",
	"archlinux":   "arch",
	"opensuse":    "sles",
}

func defaultUser(os string) string {
	if u, ok := defaultUsers[strings.ToLower(strings.ReplaceAll(os, " ", ""))]; ok {
		return u
	}
	return "root"
}

func hasCloudInit(props map[string]string) bool {
	if props["variant"] == "cloud" {
		return true
	}
	return strings.EqualFold(props["os"], "ubuntu") && props["variant"] == ""
}

func kindOf(t string) cloud.Kind {
	if t == typeVM {
		return cloud.KindVM
	}
	return cloud.KindContainer
}

const (
	savedFromProperty    = "lodger.saved-from"
	importedFromProperty = "lodger.imported-from"
)

type importState struct {
	alias string
	kind  cloud.Kind
	err   string
	since time.Time
}

const importFailureShown = 15 * time.Minute

func pendingImages(imports map[string]*importState, now time.Time) []cloud.Image {
	var out []cloud.Image
	for name, s := range imports {
		if s.err != "" && now.Sub(s.since) > importFailureShown {
			continue
		}
		img := cloud.Image{
			ID:           pendingImagePrefix + name,
			Name:         name,
			Description:  "Imported from " + s.alias,
			Kind:         s.kind,
			ImportedFrom: s.alias,
			Problem:      "Still downloading. It can be used once Incus has fetched it.",
		}
		if s.err != "" {
			img.Problem = "Downloading this image failed: " + s.err
			img.Deletable = true
		}
		out = append(out, img)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

const pendingImagePrefix = "pending:"

func imageName(img api.Image) string {
	if len(img.Aliases) > 0 {
		return img.Aliases[0].Name
	}
	if d := img.Properties["description"]; d != "" {
		return d
	}
	if len(img.Fingerprint) > 12 {
		return img.Fingerprint[:12]
	}
	return img.Fingerprint
}

type storage struct {
	pool   string
	driver string
}

const vmRootDefaultMB = 10240

func imageLimits(kind cloud.Kind, st storage) cloud.Limits {
	l := cloud.Limits{MinCPU: 1, MinMemoryMB: 512}
	switch {
	case st.pool == "":
		l.DiskNote = "Lodger can't see which storage your project uses, so it can't size the disk."
	case kind == cloud.KindVM:
		l.DiskResizable = true
		l.MinDiskMB = vmRootDefaultMB
	case st.driver == "dir":
		l.DiskNote = "Incus can't limit a container's disk on the " + st.pool + " storage pool, which uses the dir driver."
	default:
		l.DiskResizable = true
		l.MinDiskMB = 1024
	}
	return l
}

func images(list []api.Image, st storage) []cloud.Image {
	out := make([]cloud.Image, 0, len(list))
	for _, img := range list {
		desc := img.Properties["description"]
		if desc == imageName(img) {
			desc = ""
		}
		i := cloud.Image{
			ID:          img.Fingerprint,
			Name:        imageName(img),
			Description: desc,
			User:        defaultUser(img.Properties["os"]),
			Kind:        kindOf(img.Type),
			Usable:      hasCloudInit(img.Properties),
			Limits:      imageLimits(kindOf(img.Type), st),
		}
		if !i.Usable {
			i.Problem = "This image has no cloud-init, so Lodger can't put your SSH key on it. Use a cloud variant of it."
		}
		if from := img.Properties[savedFromProperty]; from != "" {
			i.SavedFrom = from
			i.Description = "Saved from " + from
			i.Deletable = true
			i.SizeMB = int(img.Size / (1 << 20))
		}
		if from := img.Properties[importedFromProperty]; from != "" {
			i.ImportedFrom = from
			i.Description = "Imported from " + from
			i.Deletable = true
			i.SizeMB = int(img.Size / (1 << 20))
		}
		out = append(out, i)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Usable != out[b].Usable {
			return out[a].Usable
		}
		return out[a].Name < out[b].Name
	})
	return out
}

func networkReach(cfg map[string]string) cloud.Reach {
	for _, key := range []string{"ipv4.address", "ipv6.address"} {
		v := cfg[key]
		if v == "" || v == "none" {
			continue
		}
		if p, err := netip.ParsePrefix(v); err == nil {
			return cloud.ReachOf(p.Addr().String())
		}
		return cloud.ReachOf(v)
	}
	return cloud.ReachNone
}

func stateReach(st *api.NetworkState) cloud.Reach {
	if st == nil {
		return cloud.ReachNone
	}
	best := cloud.ReachNone
	for _, a := range st.Addresses {
		if a.Scope != "global" {
			continue
		}
		r := cloud.ReachOf(a.Address)
		if a.Family == "inet" && r != cloud.ReachNone {
			return r
		}
		if best == cloud.ReachNone {
			best = r
		}
	}
	return best
}

func needsState(n api.Network) bool {
	if !n.Managed || (n.Type != "bridge" && n.Type != "ovn") {
		return false
	}
	return n.Config["ipv4.address"] == "" && n.Config["ipv6.address"] == ""
}

func networks(list []api.Network, states map[string]*api.NetworkState) []cloud.Network {
	var out []cloud.Network
	for _, n := range list {
		if !n.Managed {
			continue
		}
		net := cloud.Network{ID: n.Name, Name: n.Name, FreeIPs: cloud.UnknownFreeIPs, Usable: true}
		switch n.Type {
		case "bridge", "ovn":
			net.Reach = networkReach(n.Config)
			if net.Reach == cloud.ReachNone && needsState(n) {
				net.Reach = stateReach(states[n.Name])
			}
			if net.Reach == cloud.ReachNone {
				net.Usable = false
				net.Problem = "This network has no IPv4 or IPv6 subnet, so a machine on it would get no address."
			}
		default:
			net.Reach = cloud.ReachPrivate
		}
		out = append(out, net)
	}
	return out
}

func limit(r api.ProjectStateResource, scale int64) cloud.Limit {
	used := float64(r.Usage / scale)
	if r.Limit < 0 {
		return cloud.Limit{Used: used, Unlimited: true}
	}
	return cloud.Limit{Used: used, Max: float64(r.Limit / scale)}
}

func quota(state *api.ProjectState) cloud.Quota {
	unlimited := cloud.Limit{Unlimited: true}
	q := cloud.Quota{CPU: unlimited, MemoryMB: unlimited, VMs: unlimited, DiskMB: unlimited}
	if state == nil {
		return q
	}
	if r, ok := state.Resources["cpu"]; ok {
		q.CPU = limit(r, 1)
	}
	if r, ok := state.Resources["memory"]; ok {
		q.MemoryMB = limit(r, 1<<20)
	}
	if r, ok := state.Resources["instances"]; ok {
		q.VMs = limit(r, 1)
	}
	if r, ok := state.Resources["disk"]; ok {
		q.DiskMB = limit(r, 1<<20)
	}
	return q
}

func parseMemoryMB(v string) int {
	v = strings.TrimSpace(v)
	units := []struct {
		suffix string
		mb     float64
	}{
		{"TiB", 1 << 20}, {"GiB", 1 << 10}, {"MiB", 1}, {"KiB", 1.0 / 1024},
		{"TB", 1e12 / (1 << 20)}, {"GB", 1e9 / (1 << 20)}, {"MB", 1e6 / (1 << 20)}, {"kB", 1e3 / (1 << 20)},
	}
	for _, u := range units {
		if strings.HasSuffix(v, u.suffix) {
			n, err := strconv.ParseFloat(strings.TrimSuffix(v, u.suffix), 64)
			if err != nil {
				return 0
			}
			return int(n*u.mb + 0.5)
		}
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return int(n >> 20)
	}
	return 0
}

func configValue(inst api.Instance, key string) string {
	if v, ok := inst.Config[key]; ok {
		return v
	}
	return inst.ExpandedConfig[key]
}

const (
	initUnknown = ""
	initRunning = "running"
	initDone    = "done"
	initError   = "error"
	initTimeout = "timeout"
)

func parseCloudInitStatus(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(line, "status:"); i >= 0 && !strings.Contains(line[:i], "_") {
			line = line[i:]
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || strings.TrimSpace(k) != "status" {
			continue
		}
		switch strings.TrimSpace(v) {
		case "done":
			return initDone
		case "error", "degraded":
			return initError
		case "running", "not started", "not run", "disabled":
			return initRunning
		}
	}
	return initUnknown
}

type pendingState struct {
	since     time.Time
	creating  bool
	deleting  bool
	stopping  bool
	starting  bool
	disking   bool
	task      string
	createErr string
	actionErr string
}

func addresses(state *api.InstanceState, network string) []cloud.Address {
	if state == nil {
		return nil
	}
	names := make([]string, 0, len(state.Network))
	for name := range state.Network {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []cloud.Address
	for _, name := range names {
		if name == "lo" {
			continue
		}
		for _, a := range state.Network[name].Addresses {
			if a.Scope != "global" {
				continue
			}
			v := 4
			if a.Family == "inet6" {
				v = 6
			} else if a.Family != "inet" {
				continue
			}
			out = append(out, cloud.Address{IP: a.Address, Version: v, Reach: cloud.ReachOf(a.Address), Network: network})
		}
	}
	return out
}

func nicNetwork(inst api.Instance) string {
	for _, devs := range []map[string]map[string]string{inst.Devices, inst.ExpandedDevices} {
		names := make([]string, 0, len(devs))
		for name := range devs {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			d := devs[name]
			if d["type"] == "nic" && d["network"] != "" {
				return d["network"]
			}
		}
	}
	return ""
}

func waitResult(out string, code int) (state string, final bool) {
	parsed := parseCloudInitStatus(out)
	switch {
	case parsed == initRunning:
		return initRunning, false
	case code == 0 || code == 2:
		return initDone, true
	case code == 1 || parsed == initError:
		return initError, true
	default:
		return initRunning, false
	}
}

func machine(inst api.InstanceFull, project string, p *pendingState, initState string) cloud.Machine {
	m := cloud.Machine{
		ID:         inst.Name,
		Name:       inst.Name,
		EngineInfo: inst.Status,
		Image:      configValue(inst.Instance, "image.description"),
		User:       configValue(inst.Instance, loginKey),
		Created:    inst.CreatedAt.UTC(),
		Owner:      project,
		Mine:       true,
		Addresses:  addresses(inst.State, nicNetwork(inst.Instance)),
	}
	if m.User == "" {
		m.User = defaultUser(configValue(inst.Instance, "image.os"))
	}
	m.CPU, _ = strconv.Atoi(configValue(inst.Instance, "limits.cpu"))
	m.DiskMB = parseMemoryMB(inst.ExpandedDevices["root"]["size"])
	m.MemoryMB = parseMemoryMB(configValue(inst.Instance, "limits.memory"))
	m.ImageID = configValue(inst.Instance, "volatile.base_image")

	var stamps [4]*time.Time
	stamps[cloud.StageQueued] = cloud.Stamp(inst.CreatedAt)
	current := cloud.StageQueued
	failed := false

	switch {
	case p != nil && p.deleting:
		m.Status = cloud.StatusDeleting
		current = cloud.StageRunning
	case p != nil && p.stopping:
		m.Status = cloud.StatusStopping
		current = cloud.StageRunning
	case p != nil && p.createErr != "":
		m.Status = cloud.StatusFailed
		m.Problem = "Creating the machine failed: " + p.createErr
		current = cloud.StagePreparing
		failed = true
	case inst.Status == "Running":
		if inst.State != nil {
			stamps[cloud.StageBooting] = cloud.Stamp(inst.State.StartedAt)
		}
		stamps[cloud.StagePreparing] = stamps[cloud.StageQueued]
		switch {
		case initState == initError:
			m.Status = cloud.StatusFailed
			m.Problem = "cloud-init reported an error, so your SSH key or the SSH server may be missing."
			current = cloud.StageBooting
			failed = true
		case initState == initTimeout:
			m.Status = cloud.StatusFailed
			m.Problem = "cloud-init didn't finish within 20 minutes, so your SSH key or the SSH server may be missing."
			current = cloud.StageBooting
			failed = true
		case initState == initRunning || !hasGlobalAddress(m.Addresses):
			m.Status = cloud.StatusStarting
			current = cloud.StageBooting
		default:
			m.Status = cloud.StatusRunning
			current = cloud.StageRunning
		}
	case p != nil && p.creating:
		m.Status = cloud.StatusStarting
		current = cloud.StagePreparing
		stamps[cloud.StagePreparing] = cloud.Stamp(p.since)
	case p != nil && p.starting:
		m.Status = cloud.StatusStarting
		current = cloud.StageBooting
		stamps[cloud.StagePreparing] = stamps[cloud.StageQueued]
	case inst.Status == "Stopped" && initState == initRunning:
		m.Status = cloud.StatusStarting
		current = cloud.StageBooting
		stamps[cloud.StagePreparing] = stamps[cloud.StageQueued]
	case inst.Status == "Stopped" || inst.Status == "Frozen":
		m.Status = cloud.StatusStopped
		current = cloud.StageRunning
	case inst.Status == "Error":
		m.Status = cloud.StatusFailed
		current = cloud.StageBooting
		failed = true
	default:
		m.Status = cloud.StatusUnknown
		current = cloud.StageRunning
	}
	if p != nil && p.actionErr != "" {
		m.Problem = p.actionErr
	}
	if p != nil && p.disking {
		m.Busy = "Changing a disk"
	}
	if p != nil && p.task != "" {
		m.Busy = p.task
	}
	m.Disks = disksOf(inst.Instance)
	m.RestorePoints = restorePointsOf(inst.Snapshots)
	m.Progress = cloud.NewProgress(current, failed, stamps)
	m.Access = cloud.AccessFor(m)
	return m
}

func restorePointsOf(snaps []api.InstanceSnapshot) []cloud.RestorePoint {
	out := []cloud.RestorePoint{}
	for _, s := range snaps {
		name := s.Name
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		out = append(out, cloud.RestorePoint{ID: name, Name: name, Created: s.CreatedAt.UTC()})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Created.Before(out[b].Created) })
	return out
}

const snapshotsBlockedMessage = "Your provider doesn't allow restore points in this project."

func snapshotsBlocked(projectConfig map[string]string) bool {
	return projectConfig["restricted"] == "true" && projectConfig["restricted.snapshots"] != "allow"
}

var sizeKeys = []string{"limits.cpu", "limits.memory"}

func sizeConfig(size cloud.Size) map[string]string {
	return map[string]string{"limits.cpu": strconv.Itoa(size.CPU), "limits.memory": strconv.Itoa(size.MemoryMB) + "MiB"}
}

func sizeOf(config map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range sizeKeys {
		if v, ok := config[k]; ok {
			out[k] = v
		}
	}
	return out
}

func withSize(config, size map[string]string) (map[string]string, bool) {
	out := maps.Clone(config)
	changed := false
	for _, k := range sizeKeys {
		want, ok := size[k]
		if !ok {
			if _, had := out[k]; had {
				delete(out, k)
				changed = true
			}
			continue
		}
		if out[k] != want {
			out[k] = want
			changed = true
		}
	}
	return out, changed
}

func sameDevices(a, b map[string]map[string]string) bool {
	return maps.EqualFunc(a, b, func(x, y map[string]string) bool { return maps.Equal(x, y) })
}

const diskKeyPrefix = "user.lodger.disk."

type volumeRef struct{ pool, name string }

func lodgerVolumes(inst api.Instance) []volumeRef {
	var out []volumeRef
	for name, d := range inst.Devices {
		if isDataDisk(name, d) && d["pool"] != "" {
			out = append(out, volumeRef{pool: d["pool"], name: d["source"]})
		}
	}
	return out
}

func isKeptDisk(name string, d map[string]string) bool {
	return d["type"] == "disk" && d["source"] != "" && d["path"] != "/" && !isDataDisk(name, d)
}

func isDataDisk(name string, d map[string]string) bool {
	return strings.HasPrefix(name, "data-") && d["type"] == "disk" && d["source"] != "" && d["path"] != "/"
}

func disksOf(inst api.Instance) []cloud.Disk {
	root := cloud.Disk{ID: "root", Name: "Root disk", Root: true, SizeMB: parseMemoryMB(inst.ExpandedDevices["root"]["size"])}
	if inst.Type == typeVM {
		root.Device = "/dev/sda"
	} else {
		root.Device = "/"
	}
	out := []cloud.Disk{root}
	names := make([]string, 0, len(inst.Devices))
	for name, d := range inst.Devices {
		if isDataDisk(name, d) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		d := inst.Devices[name]
		disk := cloud.Disk{ID: name, Name: name, Removable: true}
		disk.SizeMB, _ = strconv.Atoi(inst.Config[diskKeyPrefix+name])
		if inst.Type == typeVM {
			disk.Device = "/dev/disk/by-id/scsi-0QEMU_QEMU_HARDDISK_incus_" + name
		} else {
			disk.Device = d["path"]
			if inst.Config[diskKeyPrefix+name+".enforced"] == "false" {
				disk.Note = "Mounted as a folder; this storage can't enforce its size."
			}
		}
		out = append(out, disk)
	}
	var kept []string
	for name, d := range inst.Devices {
		if isKeptDisk(name, d) {
			kept = append(kept, name)
		}
	}
	sort.Strings(kept)
	for _, name := range kept {
		out = append(out, cloud.Disk{ID: name, Name: name, Kept: true, Device: inst.Devices[name]["path"], Note: "Not made by Lodger, so it's kept when the machine is deleted."})
	}
	return out
}

func nextDataDisk(inst api.Instance) string {
	for n := 1; ; n++ {
		name := fmt.Sprintf("data-%d", n)
		if _, taken := inst.Devices[name]; !taken {
			return name
		}
	}
}

func hasGlobalAddress(addrs []cloud.Address) bool {
	_, ok := cloud.BestAddress(addrs)
	return ok
}

func pendingMachine(name, project string, p *pendingState) cloud.Machine {
	return machine(api.InstanceFull{Instance: api.Instance{Name: name, Status: "Pending", CreatedAt: p.since}}, project, p, initUnknown)
}

const unlockForKeys = `case "$(getent shadow "$1" | cut -d: -f2)" in '!'*) usermod -p '*' "$1" ;; esac; true`

func loginUser(user string) string {
	if user == "" {
		return "root"
	}
	return user
}

const machineIDReset = "command -v systemd-machine-id-setup >/dev/null || exit 0; rm -f /etc/machine-id && systemd-machine-id-setup"

const dhcpByMAC = `{"version":2,"ethernets":{"lodger-en":{"match":{"name":"en*"},"dhcp4":true,"dhcp-identifier":"mac"},"lodger-eth":{"match":{"name":"eth*"},"dhcp4":true,"dhcp-identifier":"mac"}}}`

func needsMachineIDReset(img cloud.Image, imgType string) bool {
	return img.SavedFrom != "" && imgType != typeVM
}

func cloudInit(user, key string, freshMachineID bool) (string, error) {
	doc := map[string]any{
		"ssh_authorized_keys": []string{key},
		"package_update":      true,
		"packages":            []string{"openssh-server"},
		"runcmd": [][]string{
			{"sh", "-c", "systemctl enable --now ssh 2>/dev/null || systemctl enable --now sshd 2>/dev/null || rc-update add sshd default 2>/dev/null; rc-service sshd start 2>/dev/null || true"},
			{"sh", "-c", unlockForKeys, "sh", loginUser(user)},
		},
	}
	if freshMachineID {
		doc["bootcmd"] = [][]string{{"cloud-init-per", "instance", "lodger-machine-id", "sh", "-c", machineIDReset}}
	}
	if user != "" && user != "root" {
		doc["users"] = []any{"default"}
	} else {
		doc["disable_root"] = false
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	return "#cloud-config\n" + string(body) + "\n", nil
}

func instancesPost(spec cloud.Spec, img cloud.Image, imgType string, size cloud.Size, key, pool string) (api.InstancesPost, error) {
	saved := img.SavedFrom != ""
	isVM := imgType == typeVM
	userData, err := cloudInit(img.User, key, saved && isVM)
	if err != nil {
		return api.InstancesPost{}, err
	}
	devices := map[string]map[string]string{
		"eth0": {"type": "nic", "name": "eth0", "network": spec.NetworkID},
	}
	if size.DiskMB > 0 {
		devices["root"] = map[string]string{"type": "disk", "path": "/", "pool": pool, "size": strconv.Itoa(size.DiskMB) + "MiB"}
	}
	t := api.InstanceTypeContainer
	if isVM {
		t = api.InstanceTypeVM
	}
	post := api.InstancesPost{
		Name:   spec.Name,
		Type:   t,
		Source: api.InstanceSource{Type: "image", Fingerprint: img.ID},
		Start:  !needsMachineIDReset(img, imgType),
		InstancePut: api.InstancePut{
			Profiles: []string{"default"},
			Config: map[string]string{
				"limits.cpu":    strconv.Itoa(size.CPU),
				"limits.memory": strconv.Itoa(size.MemoryMB) + "MiB",
				userDataKey:     userData,
				loginKey:        img.User,
			},
			Devices: devices,
		},
	}
	if saved && isVM {
		post.Config[networkKey] = dhcpByMAC
	}
	return post, nil
}
