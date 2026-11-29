package proxmox

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type resource struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	VMID     int     `json:"vmid"`
	Name     string  `json:"name"`
	Node     string  `json:"node"`
	Pool     string  `json:"pool"`
	Status   string  `json:"status"`
	Template int     `json:"template"`
	MaxCPU   float64 `json:"maxcpu"`
	MaxMem   int64   `json:"maxmem"`
	MaxDisk  int64   `json:"maxdisk"`
	Uptime   int64   `json:"uptime"`
	Lock     string  `json:"lock"`
}

type vmConfig map[string]json.RawMessage

func (c vmConfig) str(key string) string {
	raw, ok := c[key]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}

func (c vmConfig) int(key string, fallback int) int {
	if n, err := strconv.Atoi(c.str(key)); err == nil && n > 0 {
		return n
	}
	return fallback
}

type poolMember struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Storage     string `json:"storage"`
	Content     string `json:"content"`
	PluginType  string `json:"plugintype"`
	Network     string `json:"network"`
	NetworkType string `json:"network-type"`
	VMID        int    `json:"vmid"`
}

type pool struct {
	ID      string       `json:"poolid"`
	Members []poolMember `json:"members"`
}

type subnet struct {
	CIDR      string `json:"cidr"`
	Gateway   string `json:"gateway"`
	DHCPRange []struct {
		Start string `json:"start-address"`
		End   string `json:"end-address"`
	} `json:"dhcp-range"`
}

type agentInterface struct {
	Name      string `json:"name"`
	Addresses []struct {
		IP     string `json:"ip-address"`
		Type   string `json:"ip-address-type"`
		Prefix int    `json:"prefix"`
	} `json:"ip-addresses"`
}

type taskStatus struct {
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus"`
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func vmPath(node string, vmid int) string {
	return "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid)
}

var diskKey = regexp.MustCompile(`^(scsi|virtio|sata|ide)[0-9]+$`)

func isCloudInitDrive(value string) bool {
	return strings.Contains(value, "cloudinit")
}

func isCDROM(value string) bool {
	return strings.Contains(value, "media=cdrom")
}

func hasCloudInit(cfg vmConfig) bool {
	for k := range cfg {
		if diskKey.MatchString(k) && isCloudInitDrive(cfg.str(k)) {
			return true
		}
	}
	return false
}

func agentEnabled(cfg vmConfig) bool {
	v := cfg.str("agent")
	if v == "" {
		return false
	}
	for _, part := range strings.Split(v, ",") {
		switch part {
		case "1", "enabled=1":
			return true
		}
	}
	return false
}

func bootDisk(cfg vmConfig) string {
	if order := cfg.str("boot"); strings.HasPrefix(order, "order=") {
		for _, d := range strings.Split(strings.TrimPrefix(order, "order="), ";") {
			if v := cfg.str(d); diskKey.MatchString(d) && v != "" && !isCDROM(v) && !isCloudInitDrive(v) {
				return d
			}
		}
	}
	keys := diskKeys(cfg)
	if len(keys) > 0 {
		return keys[0]
	}
	return ""
}

func diskKeys(cfg vmConfig) []string {
	var keys []string
	for k := range cfg {
		v := cfg.str(k)
		if diskKey.MatchString(k) && !isCDROM(v) && !isCloudInitDrive(v) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func optionValue(value, name string) string {
	for _, part := range strings.Split(value, ",") {
		if k, v, ok := strings.Cut(part, "="); ok && k == name {
			return v
		}
	}
	return ""
}

func parseSizeMB(s string) int {
	if s == "" {
		return 0
	}
	unit := s[len(s)-1]
	n, err := strconv.ParseFloat(strings.TrimRight(s, "KMGTkmgt"), 64)
	if err != nil {
		return 0
	}
	switch unit {
	case 'K', 'k':
		return int(n / 1024)
	case 'M', 'm':
		return int(n)
	case 'G', 'g':
		return int(n * 1024)
	case 'T', 't':
		return int(n * 1024 * 1024)
	default:
		return int(n / (1024 * 1024))
	}
}

func disksOf(cfg vmConfig) []cloud.Disk {
	boot := bootDisk(cfg)
	out := []cloud.Disk{}
	for _, k := range diskKeys(cfg) {
		d := cloud.Disk{ID: k, Name: "Data disk " + strings.TrimLeft(k, "abcdefghijklmnopqrstuvwxyz"), SizeMB: parseSizeMB(optionValue(cfg.str(k), "size")), Device: k, Removable: true}
		if k == boot {
			d.Name = "Root disk"
			d.Root = true
			d.Removable = false
		}
		out = append(out, d)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Root && !out[b].Root })
	return out
}

func cpuOf(cfg vmConfig) int {
	return cfg.int("cores", 1) * cfg.int("sockets", 1)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(line)
}

func image(r resource, cfg vmConfig) cloud.Image {
	img := cloud.Image{
		ID:          strconv.Itoa(r.VMID),
		Name:        r.Name,
		Description: firstLine(cfg.str("description")),
		User:        cfg.str("ciuser"),
		CPU:         cpuOf(cfg),
		MemoryMB:    cfg.int("memory", 512),
		Kind:        cloud.KindVM,
		Usable:      true,
		SizeMB:      int(r.MaxDisk / (1024 * 1024)),
	}
	if img.Name == "" {
		img.Name = "Template " + img.ID
	}
	img.Limits = cloud.Limits{MinCPU: 1, MinMemoryMB: 512, MinDiskMB: img.SizeMB, DiskResizable: true}
	switch {
	case !hasCloudInit(cfg):
		img.Usable = false
		img.Problem = "This image has no cloud-init drive, so Lodger can't put your SSH key on it."
	case bootDisk(cfg) == "":
		img.Usable = false
		img.Problem = "This image has no disk to boot from."
	}
	return img
}

func images(resources []resource, configs map[int]vmConfig, pool string) []cloud.Image {
	out := []cloud.Image{}
	for _, r := range resources {
		cfg, ok := configs[r.VMID]
		if r.Type != "qemu" || r.Template != 1 || !ok {
			continue
		}
		img := image(r, cfg)
		if from, ok := savedFrom(cfg.str("description")); ok && r.Pool == pool {
			img.SavedFrom = from
			img.Deletable = true
		}
		out = append(out, img)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func vnetOf(member poolMember) string {
	if member.Type != "network" {
		return ""
	}
	parts := strings.Split(member.Network, "/")
	if len(parts) >= 3 && parts[0] == "vnet" {
		return parts[2]
	}
	return ""
}

func network(name string, subnets []subnet) cloud.Network {
	n := cloud.Network{ID: name, Name: name, Reach: cloud.ReachPrivate, FreeIPs: cloud.UnknownFreeIPs}
	for _, s := range subnets {
		if len(s.DHCPRange) == 0 {
			continue
		}
		n.Usable = true
		if p, err := netip.ParsePrefix(s.CIDR); err == nil {
			n.Reach = cloud.ReachOf(p.Addr().String())
		}
		n.FreeIPs = rangeSize(s)
		break
	}
	if !n.Usable {
		n.Reach = cloud.ReachNone
		n.Problem = "This network hands out no addresses automatically. A machine on it would boot without one."
	}
	return n
}

func rangeSize(s subnet) int {
	total := 0
	for _, r := range s.DHCPRange {
		a, errA := netip.ParseAddr(r.Start)
		b, errB := netip.ParseAddr(r.End)
		if errA != nil || errB != nil || !a.Is4() || !b.Is4() {
			return cloud.UnknownFreeIPs
		}
		sa, sb := a.As4(), b.As4()
		x := int(sa[0])<<24 | int(sa[1])<<16 | int(sa[2])<<8 | int(sa[3])
		y := int(sb[0])<<24 | int(sb[1])<<16 | int(sb[2])<<8 | int(sb[3])
		if y >= x {
			total += y - x + 1
		}
	}
	return total
}

func usage(machines []resource) cloud.Quota {
	var cpu, memMB, diskMB float64
	for _, r := range machines {
		cpu += r.MaxCPU
		memMB += float64(r.MaxMem / (1024 * 1024))
		diskMB += float64(r.MaxDisk / (1024 * 1024))
	}
	return cloud.Quota{
		CPU:      cloud.Limit{Used: cpu, Unlimited: true},
		MemoryMB: cloud.Limit{Used: memMB, Unlimited: true},
		VMs:      cloud.Limit{Used: float64(len(machines)), Unlimited: true},
		DiskMB:   cloud.Limit{Used: diskMB, Unlimited: true},
	}
}

func addresses(ifaces []agentInterface, network string) []cloud.Address {
	out := []cloud.Address{}
	for _, i := range ifaces {
		if i.Name == "lo" {
			continue
		}
		for _, a := range i.Addresses {
			addr, err := netip.ParseAddr(a.IP)
			if err != nil || addr.IsLoopback() || addr.IsLinkLocalUnicast() {
				continue
			}
			v := 4
			if a.Type == "ipv6" {
				v = 6
			} else if a.Type != "ipv4" {
				continue
			}
			out = append(out, cloud.Address{IP: addr.String(), Version: v, Reach: cloud.ReachOf(addr.String()), Network: network})
		}
	}
	return out
}

func bridgeOf(cfg vmConfig) string {
	return optionValue(cfg.str("net0"), "bridge")
}

func withBridge(net0, bridge string) string {
	parts := strings.Split(net0, ",")
	found := false
	for i, p := range parts {
		if strings.HasPrefix(p, "bridge=") {
			parts[i] = "bridge=" + bridge
			found = true
		}
	}
	if !found {
		parts = append(parts, "bridge="+bridge)
	}
	return strings.Join(parts, ",")
}

func encodeSSHKeys(keys string) string {
	return strings.ReplaceAll(url.QueryEscape(keys), "+", "%20")
}

func createdAt(cfg vmConfig) time.Time {
	if ctime := optionValue(cfg.str("meta"), "ctime"); ctime != "" {
		if n, err := strconv.ParseInt(ctime, 10, 64); err == nil {
			return time.Unix(n, 0).UTC()
		}
	}
	return time.Time{}
}

const imageMarker = "Created with Lodger from "

var imageMarkerPattern = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(imageMarker) + `(.+) \(template ([0-9]+)\)(?: on ([0-9TZ:-]+))?\s*$`)

func imageNote(img cloud.Image, at time.Time) string {
	return fmt.Sprintf("%s%s (template %s) on %s", imageMarker, img.Name, img.ID, at.UTC().Format(time.RFC3339))
}

const savedMarker = "Saved with Lodger from "

var savedMarkerPattern = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(savedMarker) + `(.+) on [0-9TZ:-]+\s*$`)

func savedNote(machine string, at time.Time) string {
	return fmt.Sprintf("%s%s on %s", savedMarker, machine, at.UTC().Format(time.RFC3339))
}

func savedFrom(description string) (string, bool) {
	m := savedMarkerPattern.FindStringSubmatch(description)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func dataDisks(cfg vmConfig) []string {
	boot := bootDisk(cfg)
	var out []string
	for _, k := range diskKeys(cfg) {
		if k != boot {
			out = append(out, k)
		}
	}
	return out
}

type note struct {
	image   string
	imageID string
	created time.Time
}

func noteOf(description string) note {
	m := imageMarkerPattern.FindStringSubmatch(description)
	if m == nil {
		return note{}
	}
	n := note{image: m[1], imageID: m[2]}
	if t, err := time.Parse(time.RFC3339, m[3]); err == nil {
		n.created = t.UTC()
	}
	return n
}

type pendingState struct {
	since     time.Time
	node      string
	name      string
	image     string
	imageID   string
	user      string
	cpu       int
	memoryMB  int
	creating  bool
	deleting  bool
	stopping  bool
	starting  bool
	task      string
	createErr string
	actionErr string
}

func (p *pendingState) busy() bool {
	return p.creating || p.deleting || p.stopping || p.starting || p.task != ""
}

const (
	agentDeadline    = 10 * time.Minute
	agentGrace       = 2 * time.Minute
	firstBootCaution = "This image doesn't say when its first boot is done, so for the first minutes it may still be installing updates or applying settings."
)

type observed struct {
	cfg        vmConfig
	agentUp    bool
	interfaces []agentInterface
	ipam       []cloud.Address
	snapshots  []snapshot
}

type snapshot struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Time        int64  `json:"snaptime"`
}

type ipamEntry struct {
	IP   string `json:"ip"`
	MAC  string `json:"mac"`
	VMID int    `json:"vmid"`
	VNet string `json:"vnet"`
}

func ipamAddresses(entries []ipamEntry, vmid int, mac string) []cloud.Address {
	out := []cloud.Address{}
	for _, e := range entries {
		if e.VMID != vmid || (mac != "" && !strings.EqualFold(e.MAC, mac)) {
			continue
		}
		addr, err := netip.ParseAddr(e.IP)
		if err != nil {
			continue
		}
		v := 4
		if addr.Is6() {
			v = 6
		}
		out = append(out, cloud.Address{IP: addr.String(), Version: v, Reach: cloud.ReachOf(addr.String()), Network: e.VNet})
	}
	return out
}

func macOf(cfg vmConfig) string {
	for _, part := range strings.Split(cfg.str("net0"), ",") {
		if k, v, ok := strings.Cut(part, "="); ok && strings.Count(v, ":") == 5 && k != "bridge" {
			return v
		}
	}
	return ""
}

const snapshotPrefix = "lodger"

func restorePointsOf(snaps []snapshot) []cloud.RestorePoint {
	out := []cloud.RestorePoint{}
	for _, s := range snaps {
		if s.Name == "current" {
			continue
		}
		name := strings.TrimSpace(s.Description)
		if name == "" || strings.Contains(name, "\n") {
			name = s.Name
		}
		out = append(out, cloud.RestorePoint{ID: s.Name, Name: name, Created: time.Unix(s.Time, 0).UTC()})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Created.Before(out[b].Created) })
	return out
}

func snapshotName(now time.Time, taken []cloud.RestorePoint) string {
	used := map[string]bool{}
	for _, rp := range taken {
		used[rp.ID] = true
	}
	base := snapshotPrefix + now.UTC().Format("20060102T150405")
	name := base
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	return name
}

func volumeOf(value string) string {
	v, _, _ := strings.Cut(value, ",")
	return v
}

func volumes(cfg vmConfig) map[string]string {
	out := map[string]string{}
	for _, k := range diskKeys(cfg) {
		out[k] = volumeOf(cfg.str(k))
	}
	return out
}

func sameDisks(a, b vmConfig) bool {
	va, vb := volumes(a), volumes(b)
	if len(va) != len(vb) {
		return false
	}
	for k, v := range va {
		if vb[k] != v {
			return false
		}
	}
	return true
}

func usesVolume(cfg vmConfig, volume string) bool {
	for _, v := range volumes(cfg) {
		if v == volume {
			return true
		}
	}
	return false
}

func unusedKeyFor(cfg vmConfig, volume string) string {
	for k := range cfg {
		if strings.HasPrefix(k, "unused") && volumeOf(cfg.str(k)) == volume {
			return k
		}
	}
	return ""
}

const snapshotsOffRaw = "This machine has a disk in a format that can't take snapshots, so Lodger can't save restore points of it."

func snapshotsOff(cfg vmConfig) string {
	for _, v := range volumes(cfg) {
		if strings.HasSuffix(v, ".raw") {
			return snapshotsOffRaw
		}
	}
	return ""
}

func nextDataDisk(cfg vmConfig) string {
	for i := 1; i <= 30; i++ {
		k := "scsi" + strconv.Itoa(i)
		if _, used := cfg[k]; !used {
			return k
		}
	}
	return ""
}

func diskSpec(storage, plugin string, sizeGB int) string {
	spec := storage + ":" + strconv.Itoa(sizeGB)
	if fileStorage(plugin) {
		spec += ",format=qcow2"
	}
	return spec
}

func fileStorage(plugin string) bool {
	switch plugin {
	case "dir", "nfs", "cifs", "glusterfs", "cephfs":
		return true
	}
	return false
}

func machine(r resource, o observed, pool string, p *pendingState, now time.Time) cloud.Machine {
	m := cloud.Machine{
		ID:         strconv.Itoa(r.VMID),
		Name:       r.Name,
		EngineInfo: strings.TrimSpace(r.Status + " " + r.Lock),
		CPU:        cpuOf(o.cfg),
		MemoryMB:   o.cfg.int("memory", int(r.MaxMem/(1024*1024))),
		DiskMB:     int(r.MaxDisk / (1024 * 1024)),
		User:       o.cfg.str("ciuser"),
		Owner:      pool,
		Mine:       true,
		Addresses:  addresses(o.interfaces, bridgeOf(o.cfg)),
		Disks:      disksOf(o.cfg),
	}
	n := noteOf(o.cfg.str("description"))
	m.Image, m.ImageID, m.Created = n.image, n.imageID, n.created
	if len(m.Addresses) == 0 && len(o.ipam) > 0 {
		m.Addresses = o.ipam
	}
	if m.Created.IsZero() {
		m.Created = createdAt(o.cfg)
	}
	if p != nil && p.creating {
		if m.Name == "" {
			m.Name = p.name
		}
		if m.Image == "" {
			m.Image, m.ImageID = p.image, p.imageID
		}
		if m.User == "" {
			m.User = p.user
		}
		if p.cpu > 0 {
			m.CPU, m.MemoryMB = p.cpu, p.memoryMB
		}
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.Created.IsZero() && p != nil {
		m.Created = p.since.UTC()
	}

	var stamps [4]*time.Time
	stamps[cloud.StageQueued] = cloud.Stamp(m.Created)
	current := cloud.StageQueued
	failed := false
	guessed := false
	started := time.Time{}
	if r.Status == "running" && r.Uptime > 0 {
		started = now.Add(-time.Duration(r.Uptime) * time.Second)
	}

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
	case p != nil && p.creating && r.Status != "running", r.Lock == "clone", r.Lock == "create":
		m.Status = cloud.StatusStarting
		current = cloud.StagePreparing
		if p != nil {
			stamps[cloud.StagePreparing] = cloud.Stamp(p.since)
		}
	case r.Status == "running":
		stamps[cloud.StagePreparing] = stamps[cloud.StageQueued]
		stamps[cloud.StageBooting] = cloud.Stamp(started)
		hasAddress := false
		if _, ok := cloud.BestAddress(m.Addresses); ok {
			hasAddress = true
		}
		up := !started.IsZero() && now.Sub(started) > 0
		switch {
		case o.agentUp && hasAddress:
			m.Status = cloud.StatusRunning
			current = cloud.StageRunning
		case hasAddress && (!agentEnabled(o.cfg) || (up && now.Sub(started) > agentGrace)):
			m.Status = cloud.StatusRunning
			current = cloud.StageRunning
			guessed = true
		case !hasAddress && (!agentEnabled(o.cfg) || (up && now.Sub(started) > agentDeadline)):
			m.Status = cloud.StatusRunning
			current = cloud.StageRunning
			m.Problem = "Lodger can't see this machine's address: its image has no QEMU guest agent, and Proxmox doesn't hand it an address from its own IPAM."
		default:
			m.Status = cloud.StatusStarting
			current = cloud.StageBooting
		}
	case p != nil && p.starting:
		m.Status = cloud.StatusStarting
		current = cloud.StageBooting
		stamps[cloud.StagePreparing] = stamps[cloud.StageQueued]
	case r.Status == "stopped" || r.Status == "paused":
		m.Status = cloud.StatusStopped
		current = cloud.StageRunning
	default:
		m.Status = cloud.StatusUnknown
		current = cloud.StageRunning
	}
	if p != nil && p.actionErr != "" {
		m.Problem = p.actionErr
	}
	if p != nil && p.task != "" {
		m.Busy = p.task
	}
	m.RestorePoints = restorePointsOf(o.snapshots)
	m.RestorePointsOff = snapshotsOff(o.cfg)
	m.RestorePointsAll = true
	m.Progress = cloud.NewProgress(current, failed, stamps)
	m.Access = cloud.AccessFor(m)
	if guessed && now.Sub(started) < agentDeadline && m.Access.Command != "" {
		m.Access.Hint = firstBootCaution + " " + m.Access.Hint
	}
	return m
}

const notYet = "Lodger can't do this on Proxmox yet."

func pendingMachine(id int, pool string, p *pendingState) cloud.Machine {
	return machine(resource{VMID: id, Status: "pending"}, observed{cfg: vmConfig{}}, pool, p, time.Now())
}
