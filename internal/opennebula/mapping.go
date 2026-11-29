package opennebula

import (
	"encoding/xml"
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	dyn "github.com/OpenNebula/one/src/oca/go/src/goca/dynamic"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/shared"
	tmpl "github.com/OpenNebula/one/src/oca/go/src/goca/schemas/template"
	vn "github.com/OpenNebula/one/src/oca/go/src/goca/schemas/virtualnetwork"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/vm"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type diskImage struct {
	sizeMB     int
	persistent bool
	state      string
	datastore  int
}

const (
	savedFromKey    = "LODGER_SAVED_FROM"
	importedFromKey = "LODGER_IMPORTED_FROM"
)

func images(pool *tmpl.Pool, disks map[int]diskImage, user string) []cloud.Image {
	out := make([]cloud.Image, 0, len(pool.Templates))
	for _, t := range pool.Templates {
		desc, _ := t.Template.GetStr("DESCRIPTION")
		img := cloud.Image{
			ID:          strconv.Itoa(t.ID),
			Name:        t.Name,
			Description: desc,
			User:        contextValue(&t.Template.Template, "USERNAME"),
			CPU:         vcpus(&t.Template),
			MemoryMB:    memory(&t.Template),
			Kind:        cloud.KindVM,
			Usable:      true,
			Limits:      limits(&t.Template, disks),
		}
		saved, _ := t.Template.GetStr(savedFromKey)
		imported, _ := t.Template.GetStr(importedFromKey)
		if saved != "" || imported != "" {
			img.SavedFrom, img.ImportedFrom = saved, imported
			img.Deletable = t.UName == user
			if id, ok := firstDiskImage(&t.Template); ok {
				d := disks[id]
				img.SizeMB = d.sizeMB
				busy, failed := "Still being saved. It can be used once its disk is copied.", "Saving this image failed. Delete it and save the machine again."
				if imported != "" {
					busy, failed = "Still downloading. It can be used once the provider has fetched it.", "Downloading this image failed. Check the address, delete it and try again."
				}
				switch d.state {
				case "LOCKED", "INIT":
					img.Usable, img.Problem = false, busy
				case "ERROR":
					img.Usable, img.Problem = false, failed
				}
			}
		}
		out = append(out, img)
	}
	return out
}

func savedTemplate(orig *vm.Template, name, from string, imageID, cpu, memoryMB int) string {
	skip := map[string]bool{"NAME": true, "CPU": true, "VCPU": true, "MEMORY": true, "DESCRIPTION": true, savedFromKey: true}
	root := element{key: "TEMPLATE", children: []element{
		{key: "NAME", value: name},
		{key: "CPU", value: strconv.Itoa(cpu)},
		{key: "VCPU", value: strconv.Itoa(cpu)},
		{key: "MEMORY", value: strconv.Itoa(memoryMB)},
		{key: "DESCRIPTION", value: "Saved from " + from},
		{key: savedFromKey, value: from},
	}}
	firstDisk := true
	for _, el := range orig.Elements {
		key := strings.ToUpper(el.Key())
		if skip[key] || !validKey(key) {
			continue
		}
		switch v := el.(type) {
		case *dyn.Pair:
			root.children = append(root.children, element{key: key, value: v.Value})
		case *dyn.Vector:
			vec := element{key: key}
			isRoot := key == "DISK" && firstDisk
			if isRoot {
				firstDisk = false
				vec.children = append(vec.children, element{key: "IMAGE_ID", value: strconv.Itoa(imageID)})
			}
			for _, p := range v.Pairs {
				k := strings.ToUpper(p.Key())
				if !validKey(k) || isRoot && imageKeys[k] {
					continue
				}
				vec.children = append(vec.children, element{key: k, value: p.Value})
			}
			if vec.children == nil {
				vec.children = []element{}
			}
			root.children = append(root.children, vec)
		}
	}
	var b strings.Builder
	writeElement(&b, root)
	return b.String()
}

func importImageTemplate(name, url string) string {
	root := element{key: "TEMPLATE", children: []element{
		{key: "NAME", value: name},
		{key: "PATH", value: url},
		{key: "TYPE", value: "OS"},
		{key: "PERSISTENT", value: "NO"},
		{key: "DEV_PREFIX", value: "vd"},
		{key: "DESCRIPTION", value: "Imported from " + url},
	}}
	var b strings.Builder
	writeElement(&b, root)
	return b.String()
}

func importedTemplate(name, url, user string, imageID int) string {
	root := element{key: "TEMPLATE", children: []element{
		{key: "NAME", value: name},
		{key: "CPU", value: "1"},
		{key: "VCPU", value: "1"},
		{key: "MEMORY", value: "1024"},
		{key: "DESCRIPTION", value: "Imported from " + url},
		{key: importedFromKey, value: url},
		{key: "OS", children: []element{{key: "ARCH", value: "x86_64"}}},
		{key: "DISK", children: []element{{key: "IMAGE_ID", value: strconv.Itoa(imageID)}}},
		{key: "CONTEXT", children: []element{
			{key: "NETWORK", value: "YES"},
			{key: "SSH_PUBLIC_KEY", value: "$USER[SSH_PUBLIC_KEY]"},
			{key: "SET_HOSTNAME", value: "$NAME"},
			{key: "USERNAME", value: user},
			{key: "REPORT_READY", value: "NO"},
		}},
	}}
	var b strings.Builder
	writeElement(&b, root)
	return b.String()
}

var imageKeys = map[string]bool{"IMAGE": true, "IMAGE_ID": true, "IMAGE_UNAME": true, "IMAGE_UID": true, "SIZE": true}

func firstDiskImage(t *vm.Template) (int, bool) {
	for _, d := range t.GetDisks() {
		if id, err := d.GetI(shared.ImageID); err == nil {
			return id, true
		}
	}
	return 0, false
}

func limits(t *vm.Template, disks map[int]diskImage) cloud.Limits {
	l := cloud.Limits{MinCPU: 1, MinMemoryMB: 512}
	if lo, hi, ok := userInputRange(t, "VCPU"); ok {
		l.MinCPU, l.MaxCPU = max(1, int(math.Ceil(lo))), int(hi)
	}
	if lo, hi, ok := userInputRange(t, "MEMORY"); ok {
		l.MinMemoryMB, l.MaxMemoryMB = max(512, int(lo)), int(hi)
	}
	id, ok := firstDiskImage(t)
	if !ok {
		l.DiskNote = "This image has no disk Lodger can resize."
		return l
	}
	img, known := disks[id]
	switch {
	case !known:
		l.DiskNote = "Lodger can't read this image's disk, so it can't resize it."
	case img.persistent:
		l.DiskNote = "This image is persistent, so its disk can't be resized here."
	default:
		l.DiskResizable = true
		l.MinDiskMB = img.sizeMB
	}
	if d := t.GetDisks(); len(d) > 0 {
		if size, err := d[0].GetI(shared.Size); err == nil && size > l.MinDiskMB {
			l.MinDiskMB = size
		}
	}
	return l
}

func userInputRange(t *vm.Template, key string) (float64, float64, bool) {
	inputs, err := t.GetVector("USER_INPUTS")
	if err != nil {
		return 0, 0, false
	}
	raw, err := inputs.GetStr(key)
	if err != nil {
		return 0, 0, false
	}
	parts := strings.Split(raw, "|")
	if len(parts) < 4 {
		return 0, 0, false
	}
	kind, params := parts[1], parts[3]
	switch {
	case strings.HasPrefix(kind, "range"):
		lo, hi, ok := strings.Cut(params, "..")
		if !ok {
			return 0, 0, false
		}
		a, err1 := strconv.ParseFloat(strings.TrimSpace(lo), 64)
		b, err2 := strconv.ParseFloat(strings.TrimSpace(hi), 64)
		if err1 != nil || err2 != nil {
			return 0, 0, false
		}
		return a, b, true
	case kind == "list":
		var vals []float64
		for _, v := range strings.Split(params, ",") {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				vals = append(vals, f)
			}
		}
		if len(vals) == 0 {
			return 0, 0, false
		}
		return slices.Min(vals), slices.Max(vals), true
	}
	return 0, 0, false
}

func vcpus(t *vm.Template) int {
	if v, err := t.GetVCPU(); err == nil && v > 0 {
		return v
	}
	if c, err := t.GetCPU(); err == nil && c > 0 {
		return int(math.Ceil(c))
	}
	return 0
}

func memory(t *vm.Template) int {
	m, _ := t.GetMemory()
	return m
}

func contextValue(t *dyn.Template, key string) string {
	ctx, err := t.GetVector("CONTEXT")
	if err != nil {
		return ""
	}
	v, _ := ctx.GetStr(key)
	return v
}

var ipTypes = map[string]bool{
	"IP4":          true,
	"IP4_6":        true,
	"IP6":          true,
	"IP6_STATIC":   true,
	"IP4_6_STATIC": true,
}

type netPlan struct {
	network cloud.Network
	arID    string
}

func plan(v vn.VirtualNetwork) netPlan {
	p := netPlan{network: cloud.Network{ID: strconv.Itoa(v.ID), Name: v.Name, Reach: cloud.ReachNone}}
	firstFreeIsEther := false
	sawFree := false
	for _, ar := range v.ARs {
		free := ar.Size - atoi(ar.UsedLeases)
		if !ipTypes[ar.Type] {
			if free > 0 && !sawFree {
				firstFreeIsEther = true
			}
			if free > 0 {
				sawFree = true
			}
			continue
		}
		if free > 0 {
			sawFree = true
		}
		p.network.FreeIPs += max(free, 0)
		if p.network.Reach == cloud.ReachNone {
			p.network.Reach = arReach(ar)
		}
		if p.arID == "" && free > 0 {
			p.arID = ar.ID
		}
	}
	switch {
	case p.network.Reach == cloud.ReachNone && len(v.ARs) > 0:
		p.network.Problem = "This network only hands out MAC addresses, no IPs. A machine on it would boot without an address."
	case len(v.ARs) == 0:
		p.network.Problem = "This network has no address ranges you can see."
	case p.network.FreeIPs == 0:
		p.network.Problem = "No free addresses left on this network."
	default:
		p.network.Usable = true
	}
	if !firstFreeIsEther {
		p.arID = ""
	}
	return p
}

func arReach(ar vn.AR) cloud.Reach {
	if ar.IP != "" {
		return cloud.ReachOf(ar.IP)
	}
	if ar.GlobalPrefix != "" {
		return cloud.ReachPublic
	}
	if ar.ULAPrefix != "" {
		return cloud.ReachPrivate
	}
	return cloud.ReachNone
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

const (
	readyGrace       = 5 * time.Minute
	firstBootWindow  = 10 * time.Minute
	firstBootCaution = "This image doesn't say when its first boot is done, so for the first minutes it may still be installing updates or applying settings."
)

func reportsReady(v *vm.VM) bool {
	t := &v.Template.Template
	return strings.EqualFold(contextValue(t, "REPORT_READY"), "YES") && contextValue(t, "ONEGATE_ENDPOINT") != ""
}

type gateDown func(endpoint string) bool

func waitsForReady(v *vm.VM, down gateDown) bool {
	if !reportsReady(v) {
		return false
	}
	return down == nil || !down(contextValue(&v.Template.Template, "ONEGATE_ENDPOINT"))
}

func runningSince(v *vm.VM, resumed time.Time) time.Time {
	started := time.Unix(int64(v.STime), 0)
	if n := len(v.HistoryRecords); n > 0 && v.HistoryRecords[n-1].RSTime > 0 {
		started = time.Unix(int64(v.HistoryRecords[n-1].RSTime), 0)
	}
	if resumed.After(started) {
		started = resumed
	}
	return started
}

func waitingForReady(v *vm.VM, st cloud.Status, now, resumed time.Time, down gateDown) (waiting, gaveUp bool) {
	if st != cloud.StatusRunning || !waitsForReady(v, down) {
		return false, false
	}
	if ready, _ := v.UserTemplate.GetStr("READY"); strings.EqualFold(ready, "YES") {
		return false, false
	}
	if now.Sub(runningSince(v, resumed)) < readyGrace {
		return true, false
	}
	return false, true
}

func machine(v *vm.VM, imageNames map[string]string, user string, now, resumed time.Time) cloud.Machine {
	return machineWith(v, imageNames, user, now, resumed, nil)
}

func machineWith(v *vm.VM, imageNames map[string]string, user string, now, resumed time.Time, down gateDown) cloud.Machine {
	state, lcm, _ := v.StateString()
	m := cloud.Machine{
		ID:         strconv.Itoa(v.ID),
		Name:       v.Name,
		Status:     status(state, lcm),
		EngineInfo: strings.Trim(state+" "+lcm, " "),
		CPU:        vcpus(&v.Template),
		MemoryMB:   memory(&v.Template),
		DiskMB:     firstDiskSize(&v.Template),
		Disks:      disks(&v.Template),
		Busy:       busy(lcm),
		User:       contextValue(&v.Template.Template, "USERNAME"),
		Created:    time.Unix(int64(v.STime), 0).UTC(),
		Owner:      v.UName,
		Mine:       v.UName == user,
	}
	if id, err := v.Template.GetStr("TEMPLATE_ID"); err == nil {
		m.ImageID = id
		m.Image = imageNames[id]
	}
	for _, nic := range v.Template.GetNICs() {
		m.Addresses = append(m.Addresses, nicAddresses(nic)...)
	}
	if !m.Mine {
		down = nil
	}
	waiting, gaveUp := waitingForReady(v, m.Status, now, resumed, down)
	if waiting {
		m.Status = cloud.StatusStarting
	}
	if gaveUp {
		m.Problem = "The machine didn't report that it finished booting, so SSH may not work yet."
	}
	if len(m.Disks) > 0 {
		m.RestorePoints = restorePoints(v, m.Disks[0].ID)
		m.RestorePointMB = m.Disks[0].SizeMB
	}
	m.Access = cloud.AccessFor(m)
	if m.Status == cloud.StatusRunning && !waitsForReady(v, down) && m.Access.Ready && now.Sub(runningSince(v, resumed)) < firstBootWindow {
		m.Access.Hint = firstBootCaution + " " + m.Access.Hint
	}
	m.Progress = progress(v, state, lcm, m.Status)
	if waiting {
		m.Progress = cloud.NewProgress(cloud.StageBooting, false, stampsOf(m.Progress))
	}
	return m
}

func stampsOf(p cloud.Progress) [4]*time.Time {
	var out [4]*time.Time
	for i := range out {
		if i < len(p.Stages) {
			out[i] = p.Stages[i].At
		}
	}
	return out
}

func disks(t *vm.Template) []cloud.Disk {
	var out []cloud.Disk
	for i, d := range t.GetDisks() {
		id, _ := d.Get(shared.DiskID)
		size, _ := d.GetI(shared.Size)
		target, _ := d.Get(shared.TargetDisk)
		kind, _ := d.Get("TYPE")
		name, _ := d.Get("IMAGE")
		disk := cloud.Disk{ID: id, Name: name, SizeMB: size, Root: i == 0}
		if target != "" {
			disk.Device = "/dev/" + target
		}
		if persistent, _ := d.Get("PERSISTENT"); strings.EqualFold(persistent, "YES") {
			disk.Kept = true
			disk.Note = "A persistent image, so it's kept when the machine is deleted."
		}
		if strings.EqualFold(kind, "fs") && !disk.Root {
			disk.Removable = true
			disk.Name = "Data disk " + id
		}
		if disk.Root {
			disk.Name = "Root disk"
		} else if disk.Name == "" {
			disk.Name = "Disk " + id
		}
		out = append(out, disk)
	}
	return out
}

func busy(lcm string) string {
	switch {
	case strings.HasPrefix(lcm, "HOTPLUG_SAVEAS"):
		return "Saving an image"
	case strings.HasPrefix(lcm, "HOTPLUG"):
		return "Changing a disk"
	case strings.HasPrefix(lcm, "DISK_SNAPSHOT_REVERT"):
		return "Restoring"
	case strings.HasPrefix(lcm, "DISK_SNAPSHOT_DELETE"):
		return "Deleting a restore point"
	case strings.HasPrefix(lcm, "DISK_SNAPSHOT"):
		return "Saving a restore point"
	}
	return ""
}

func restorePoints(v *vm.VM, rootDiskID string) []cloud.RestorePoint {
	out := []cloud.RestorePoint{}
	for _, ds := range v.Snapshots {
		if strconv.Itoa(ds.DiskID) != rootDiskID {
			continue
		}
		for _, snap := range ds.Snapshots {
			out = append(out, cloud.RestorePoint{
				ID:      strconv.Itoa(snap.ID),
				Name:    snap.Name,
				Created: time.Unix(int64(snap.Date), 0).UTC(),
			})
		}
	}
	return out
}

func volatileDisk(sizeGB int) string {
	return fmt.Sprintf(`DISK=[TYPE="fs",SIZE="%d",DEV_PREFIX="vd"]`, sizeGB*1024)
}

func firstDiskSize(t *vm.Template) int {
	if d := t.GetDisks(); len(d) > 0 {
		if size, err := d[0].GetI(shared.Size); err == nil {
			return size
		}
	}
	return 0
}

func stage(state, lcm string) int {
	switch state {
	case "INIT", "PENDING", "HOLD", "CLONING", "CLONING_FAILURE":
		return cloud.StageQueued
	case "ACTIVE":
	default:
		return cloud.StageRunning
	}
	switch {
	case strings.HasPrefix(lcm, "PROLOG"):
		return cloud.StagePreparing
	case strings.HasPrefix(lcm, "BOOT"), lcm == "LCM_INIT":
		return cloud.StageBooting
	default:
		return cloud.StageRunning
	}
}

func progress(v *vm.VM, state, lcm string, st cloud.Status) cloud.Progress {
	var stamps [4]*time.Time
	stamps[cloud.StageQueued] = cloud.Stamp(time.Unix(int64(v.STime), 0))
	if n := len(v.HistoryRecords); n > 0 {
		h := v.HistoryRecords[n-1]
		stamps[cloud.StagePreparing] = cloud.Stamp(time.Unix(int64(h.PSTime), 0))
		stamps[cloud.StageBooting] = cloud.Stamp(time.Unix(int64(h.RSTime), 0))
	}
	return cloud.NewProgress(stage(state, lcm), st == cloud.StatusFailed, stamps)
}

func nicAddresses(nic shared.NIC) []cloud.Address {
	network, _ := nic.Get(shared.Network)
	var out []cloud.Address
	if ip, err := nic.Get(shared.IP); err == nil && ip != "" {
		out = append(out, cloud.Address{IP: ip, Version: 4, Reach: cloud.ReachOf(ip), Network: network})
	}
	for _, key := range []shared.NICKeys{shared.IP6_GLOBAL, shared.IP6} {
		if ip, err := nic.Get(key); err == nil && ip != "" {
			out = append(out, cloud.Address{IP: ip, Version: 6, Reach: cloud.ReachOf(ip), Network: network})
			break
		}
	}
	return out
}

func status(state, lcm string) cloud.Status {
	switch state {
	case "INIT", "PENDING", "HOLD", "CLONING":
		return cloud.StatusQueued
	case "CLONING_FAILURE":
		return cloud.StatusFailed
	case "POWEROFF", "STOPPED", "SUSPENDED", "UNDEPLOYED":
		return cloud.StatusStopped
	case "DONE":
		return cloud.StatusDeleted
	case "ACTIVE":
	default:
		return cloud.StatusUnknown
	}
	switch {
	case (strings.HasPrefix(lcm, "HOTPLUG") || strings.HasPrefix(lcm, "DISK_SNAPSHOT")) && (strings.HasSuffix(lcm, "_POWEROFF") || strings.HasSuffix(lcm, "_SUSPENDED")):
		return cloud.StatusStopped
	case lcm == "RUNNING", strings.HasPrefix(lcm, "HOTPLUG"), strings.HasPrefix(lcm, "DISK_SNAPSHOT"):
		return cloud.StatusRunning
	case strings.Contains(lcm, "FAILURE"):
		return cloud.StatusFailed
	case lcm == "UNKNOWN":
		return cloud.StatusUnknown
	case lcm == "SHUTDOWN", lcm == "EPILOG", strings.HasPrefix(lcm, "CLEANUP"):
		return cloud.StatusDeleting
	case strings.HasPrefix(lcm, "SHUTDOWN_"), strings.HasPrefix(lcm, "EPILOG_"):
		return cloud.StatusStopping
	default:
		return cloud.StatusStarting
	}
}

const (
	quotaDefault   = -1
	quotaUnlimited = -2
)

func vmLimits(q, defaults shared.QuotasList) (cpu, mem, vms, disk cloud.Limit) {
	unlimited := cloud.Limit{Unlimited: true}
	if len(q.VM) == 0 {
		return unlimited, unlimited, unlimited, unlimited
	}
	cur := q.VM[0]
	var def *shared.VMQuota
	if len(defaults.VM) > 0 {
		def = &defaults.VM[0]
	}
	cpu = limit(float64(cur.CPUUsed), float64(cur.CPU), defaultOf(def, func(d *shared.VMQuota) float64 { return float64(d.CPU) }))
	mem = limit(float64(cur.MemoryUsed), float64(cur.Memory), defaultOf(def, func(d *shared.VMQuota) float64 { return float64(d.Memory) }))
	vms = limit(float64(cur.VMsUsed), float64(cur.VMs), defaultOf(def, func(d *shared.VMQuota) float64 { return float64(d.VMs) }))
	disk = limit(float64(cur.SystemDiskSizeUsed), float64(cur.SystemDiskSize), defaultOf(def, func(d *shared.VMQuota) float64 { return float64(d.SystemDiskSize) }))
	return cpu, mem, vms, disk
}

func defaultOf(d *shared.VMQuota, f func(*shared.VMQuota) float64) float64 {
	if d == nil {
		return quotaUnlimited
	}
	return f(d)
}

func limit(used, max, def float64) cloud.Limit {
	if max == quotaDefault {
		max = def
	}
	if max < 0 {
		return cloud.Limit{Used: used, Unlimited: true}
	}
	return cloud.Limit{Used: used, Max: max}
}

func tighter(a, b cloud.Limit) cloud.Limit {
	if a.Unlimited {
		return b
	}
	if b.Unlimited {
		return a
	}
	if b.Left() < a.Left() {
		return b
	}
	return a
}

func datastoreLimit(q, defaults shared.QuotasList) cloud.Limit {
	out := cloud.Limit{Unlimited: true}
	for _, ds := range q.Datastore {
		def := float64(quotaUnlimited)
		for _, d := range defaults.Datastore {
			if d.ID == ds.ID {
				def = float64(d.Size)
			}
		}
		out = tighter(out, limit(float64(ds.SizeUsed), float64(ds.Size), def))
	}
	return out
}

func combineQuota(user, userDefaults, group, groupDefaults shared.QuotasList) cloud.Quota {
	uc, um, uv, ud := vmLimits(user, userDefaults)
	gc, gm, gv, gd := vmLimits(group, groupDefaults)
	disk := tighter(tighter(ud, gd), tighter(datastoreLimit(user, userDefaults), datastoreLimit(group, groupDefaults)))
	return cloud.Quota{CPU: tighter(uc, gc), MemoryMB: tighter(um, gm), VMs: tighter(uv, gv), DiskMB: disk}
}

var sizeKeys = map[string]bool{"CPU": true, "VCPU": true, "MEMORY": true}

func userInputDefaults(t *vm.Template) []element {
	inputs, err := t.GetVector("USER_INPUTS")
	if err != nil {
		return nil
	}
	var out []element
	for _, p := range inputs.Pairs {
		key := strings.ToUpper(p.Key())
		if sizeKeys[key] || !validKey(key) {
			continue
		}
		parts := strings.Split(p.Value, "|")
		if len(parts) < 5 {
			continue
		}
		if def := strings.TrimSpace(parts[len(parts)-1]); def != "" {
			out = append(out, element{key: key, value: def})
		}
	}
	return out
}

var replacedContextKeys = map[string]bool{
	"SSH_PUBLIC_KEY": true,
	"NETWORK":        true,
}

type element struct {
	key      string
	value    string
	children []element
}

func freeIP(v vn.VirtualNetwork, arID string, skip map[string]bool) (string, error) {
	for _, ar := range v.ARs {
		if ar.ID != arID {
			continue
		}
		start, err := netip.ParseAddr(ar.IP)
		if err != nil || !start.Is4() {
			return "", fmt.Errorf("address range %s of network %s has no IPv4 start address", arID, v.Name)
		}
		used := map[string]bool{}
		for _, l := range ar.Leases {
			used[l.IP] = true
		}
		addr := start
		for range ar.Size {
			if !used[addr.String()] && !skip[addr.String()] {
				return addr.String(), nil
			}
			addr = addr.Next()
		}
		return "", fmt.Errorf("no free address left in range %s of network %s", arID, v.Name)
	}
	return "", fmt.Errorf("network %s has no address range %s", v.Name, arID)
}

func diskElements(base *vm.Template, sizeMB int) []element {
	var out []element
	for i, d := range base.GetDisks() {
		disk := element{key: "DISK"}
		for _, p := range d.Pairs {
			key := strings.ToUpper(p.Key())
			if !validKey(key) || i == 0 && key == "SIZE" {
				continue
			}
			disk.children = append(disk.children, element{key: key, value: p.Value})
		}
		if i == 0 {
			disk.children = append(disk.children, element{key: "SIZE", value: strconv.Itoa(sizeMB)})
		}
		out = append(out, disk)
	}
	return out
}

func leaseTaken(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Cannot get IP/MAC lease")
}

func extraTemplate(base *vm.Template, size cloud.Size, networkID, ip, sshKey string) string {
	nic := element{key: "NIC", children: []element{{key: "NETWORK_ID", value: networkID}}}
	if ip != "" {
		nic.children = append(nic.children, element{key: "IP", value: ip})
	}
	ctx := element{key: "CONTEXT"}
	hasHostname, decidesReady, hasToken := false, false, false
	if old, err := base.GetVector("CONTEXT"); err == nil {
		for _, p := range old.Pairs {
			key := strings.ToUpper(p.Key())
			if replacedContextKeys[key] || strings.HasPrefix(key, "ETH") || !validKey(key) {
				continue
			}
			switch key {
			case "SET_HOSTNAME":
				hasHostname = true
			case "REPORT_READY":
				decidesReady = true
			case "TOKEN":
				hasToken = true
			}
			ctx.children = append(ctx.children, element{key: key, value: p.Value})
		}
	}
	ctx.children = append(ctx.children,
		element{key: "NETWORK", value: "YES"},
		element{key: "SSH_PUBLIC_KEY", value: sshKey},
	)
	if !hasHostname {
		ctx.children = append(ctx.children, element{key: "SET_HOSTNAME", value: "$NAME"})
	}
	if !decidesReady {
		ctx.children = append(ctx.children, element{key: "REPORT_READY", value: "YES"})
		if !hasToken {
			ctx.children = append(ctx.children, element{key: "TOKEN", value: "YES"})
		}
	}
	root := element{key: "TEMPLATE", children: []element{
		{key: "CPU", value: strconv.Itoa(size.CPU)},
		{key: "VCPU", value: strconv.Itoa(size.CPU)},
		{key: "MEMORY", value: strconv.Itoa(size.MemoryMB)},
		nic,
		ctx,
	}}
	root.children = append(root.children, userInputDefaults(base)...)
	if size.DiskMB > 0 {
		root.children = append(root.children, diskElements(base, size.DiskMB)...)
	}
	var b strings.Builder
	writeElement(&b, root)
	return b.String()
}

func writeElement(b *strings.Builder, e element) {
	b.WriteString("<" + e.key + ">")
	if e.children == nil {
		xml.EscapeText(b, []byte(e.value))
	}
	for _, c := range e.children {
		writeElement(b, c)
	}
	b.WriteString("</" + e.key + ">")
}

var keyPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func validKey(k string) bool {
	return keyPattern.MatchString(k)
}

func parseID(id string) (int, error) {
	n, err := strconv.Atoi(id)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: %q", cloud.ErrNotFound, id)
	}
	return n, nil
}
