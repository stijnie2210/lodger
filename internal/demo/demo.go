package demo

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type entry struct {
	machine   cloud.Machine
	createdAt time.Time
	deletedAt time.Time
	stopAt    time.Time
	startAt   time.Time
	failAt    int
	disks     []cloud.Disk
	nextDisk  int
	points    []cloud.RestorePoint
	nextPoint int
	busyUntil time.Time
	busyWith  string
	imageID   string
}

const demoUser = "you"

var stageStarts = [...]time.Duration{0, 2 * time.Second, 5 * time.Second, 9 * time.Second}

type Engine struct {
	mu       sync.Mutex
	now      func() time.Time
	home     string
	nextID   int
	nextIP   int
	machines map[string]*entry
	saved    []cloud.Image
	savedAt  map[string]time.Time
	nextImg  int
}

var images = []cloud.Image{
	{ID: "1", Name: "Ubuntu 26.04", Description: "Ubuntu Server LTS", User: "ubuntu", CPU: 1, MemoryMB: 2048, Kind: cloud.KindVM, Usable: true, Limits: vmLimits(3584)},
	{ID: "2", Name: "Debian 13", Description: "Debian stable, minimal", User: "debian", CPU: 1, MemoryMB: 1024, Kind: cloud.KindVM, Usable: true, Limits: vmLimits(2048)},
	{ID: "3", Name: "Rocky Linux 10", Description: "RHEL-compatible", User: "rocky", CPU: 1, MemoryMB: 2048, Kind: cloud.KindVM, Usable: true, Limits: vmLimits(10240)},
	{ID: "4", Name: "Alpine 3.20", Description: "Minimal, no cloud-init", User: "root", CPU: 1, MemoryMB: 512, Kind: cloud.KindContainer, Problem: "This image has no cloud-init, so Lodger can't put your SSH key on it.", Limits: cloud.Limits{MinCPU: 1, MinMemoryMB: 512, DiskNote: "Disk size can't be set for containers on this storage."}},
}

func vmLimits(diskMB int) cloud.Limits {
	return cloud.Limits{MinCPU: 1, MinMemoryMB: 512, MinDiskMB: diskMB, DiskResizable: true}
}

var networks = []cloud.Network{
	{ID: "14", Name: "public", Reach: cloud.ReachPublic, FreeIPs: 8, Usable: true},
	{ID: "12", Name: "internal", Reach: cloud.ReachPrivate, FreeIPs: 47, Usable: true},
	{ID: "17", Name: "storage-l2", Reach: cloud.ReachNone, Problem: "This network only hands out MAC addresses, no IPs. A machine on it would boot without an address."},
}

var demoKey = cloud.ParseAuthorizedKeys("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDemoKeyOnlyForTheDemoEngine demo@lodger", "demo")

const (
	quotaCPU    = 16
	quotaMemory = 32768
	quotaDiskMB = 200 * 1024
)

func New(home string, now func() time.Time) *Engine {
	if now == nil {
		now = time.Now
	}
	e := &Engine{now: now, home: home, nextID: 100, nextIP: 10, machines: map[string]*entry{}}
	db := e.seed(cloud.Spec{Name: "db-1", ImageID: "3", SizeID: "l", NetworkID: "12"}, 9*24*time.Hour, -1)
	db.machine.Owner = "alex"
	db.machine.Problem = "The machine didn't report that it finished booting, so SSH may not work yet."
	web := e.seed(cloud.Spec{Name: "web-1", ImageID: "1", SizeID: "m", NetworkID: "14"}, 48*time.Hour, -1)
	web.points = []cloud.RestorePoint{{ID: "0", Name: "before-upgrade", Created: e.now().Add(-26 * time.Hour)}}
	web.nextPoint = 1
	e.seed(cloud.Spec{Name: "ci-runner", ImageID: "1", SizeID: "s", NetworkID: "14"}, 3*time.Hour, cloud.StageBooting).machine.Problem = "The host couldn't start this machine: it ran out of memory while booting."
	return e
}

func (e *Engine) seed(spec cloud.Spec, age time.Duration, failAt int) *entry {
	en := e.add(spec)
	en.createdAt = e.now().Add(-age)
	en.machine.Created = en.createdAt
	en.failAt = failAt
	return en
}

func (e *Engine) Info(ctx context.Context) cloud.EngineInfo {
	return cloud.EngineInfo{Name: "Demo", ScopeKind: "group", Scope: "demo", Owners: true, Import: cloud.ImportFromURL}
}

func (e *Engine) add(spec cloud.Spec) *entry {
	img := images[0]
	for _, i := range append(slices.Clone(images), e.saved...) {
		if i.ID == spec.ImageID {
			img = i
		}
	}
	size, _ := cloud.ResolveSize(spec, img)
	disk := size.DiskMB
	if disk == 0 {
		disk = img.Limits.MinDiskMB
	}
	id := strconv.Itoa(e.nextID)
	e.nextID++
	m := cloud.Machine{
		ID:       id,
		Name:     spec.Name,
		CPU:      size.CPU,
		MemoryMB: size.MemoryMB,
		DiskMB:   disk,
		Image:    img.Name,
		User:     img.User,
		Created:  e.now(),
		Owner:    demoUser,
	}
	e.nextIP++
	switch spec.NetworkID {
	case "14":
		m.Addresses = []cloud.Address{
			{IP: fmt.Sprintf("203.0.113.%d", e.nextIP), Version: 4, Reach: cloud.ReachPublic, Network: "public"},
			{IP: fmt.Sprintf("2001:db8:100::%x", e.nextIP), Version: 6, Reach: cloud.ReachPublic, Network: "public"},
		}
	case "12":
		m.Addresses = []cloud.Address{{IP: fmt.Sprintf("10.42.7.%d", e.nextIP), Version: 4, Reach: cloud.ReachPrivate, Network: "internal"}}
	}
	en := &entry{machine: m, createdAt: e.now(), failAt: -1, imageID: img.ID}
	e.machines[id] = en
	return en
}

var engineInfo = [...]string{"PENDING", "ACTIVE PROLOG", "ACTIVE BOOT", "ACTIVE RUNNING"}

func (e *Engine) view(en *entry) cloud.Machine {
	m := en.machine
	m.Mine = m.Owner == demoUser
	age := e.now().Sub(en.createdAt)
	current := cloud.StageQueued
	for i, start := range stageStarts {
		if age >= start {
			current = i
		}
	}
	failed := en.failAt >= 0 && current >= en.failAt
	if failed {
		current = en.failAt
	}
	var stamps [4]*time.Time
	for i := 0; i <= current; i++ {
		stamps[i] = cloud.Stamp(en.createdAt.Add(stageStarts[i]))
	}
	m.EngineInfo = engineInfo[current]
	switch {
	case !en.deletedAt.IsZero():
		m.Status = cloud.StatusDeleting
		m.EngineInfo = "ACTIVE SHUTDOWN"
	case !en.stopAt.IsZero() && en.stopAt.After(en.startAt):
		m.Status = cloud.StatusStopped
		m.EngineInfo = "POWEROFF"
		if e.now().Sub(en.stopAt) < 3*time.Second {
			m.Status = cloud.StatusStopping
			m.EngineInfo = "ACTIVE SHUTDOWN_POWEROFF"
		}
	case !en.startAt.IsZero() && e.now().Sub(en.startAt) < 4*time.Second:
		m.Status = cloud.StatusStarting
		m.EngineInfo = "ACTIVE BOOT_POWEROFF"
		current = cloud.StageBooting
	case failed:
		m.Status = cloud.StatusFailed
		m.EngineInfo = "ACTIVE BOOT_FAILURE"
	case current == cloud.StageQueued:
		m.Status = cloud.StatusQueued
	case current == cloud.StageRunning:
		m.Status = cloud.StatusRunning
	default:
		m.Status = cloud.StatusStarting
	}
	m.Disks = append([]cloud.Disk{{ID: "0", Name: "Root disk", SizeMB: m.DiskMB, Root: true, Device: "/dev/vda"}}, en.disks...)
	m.ImageID = en.imageID
	m.RestorePoints = append([]cloud.RestorePoint{}, en.points...)
	m.RestorePointMB = m.DiskMB
	if e.now().Before(en.busyUntil) {
		m.Busy = en.busyWith
	}
	m.Access = cloud.AccessFor(m)
	m.Progress = cloud.NewProgress(current, failed, stamps)
	return m
}

func (e *Engine) reap() {
	for id, en := range e.machines {
		if !en.deletedAt.IsZero() && e.now().Sub(en.deletedAt) > 4*time.Second {
			delete(e.machines, id)
		}
	}
}

func (e *Engine) quota() cloud.Quota {
	q := cloud.Quota{
		CPU:      cloud.Limit{Max: quotaCPU},
		MemoryMB: cloud.Limit{Max: quotaMemory},
		VMs:      cloud.Limit{Unlimited: true},
		DiskMB:   cloud.Limit{Max: quotaDiskMB},
	}
	for _, en := range e.machines {
		q.CPU.Used += float64(en.machine.CPU)
		q.MemoryMB.Used += float64(en.machine.MemoryMB)
		q.VMs.Used++
		for _, d := range en.disks {
			q.DiskMB.Used += float64(d.SizeMB)
		}
		q.DiskMB.Used += float64(len(en.points) * en.machine.DiskMB)
	}
	for _, img := range e.saved {
		q.DiskMB.Used += float64(img.SizeMB)
	}
	return q
}

func (e *Engine) offer() cloud.Offer {
	q := e.quota()
	keys := cloud.LocalKeys(e.home)
	if len(keys) == 0 {
		keys = demoKey
	}
	return cloud.Offer{
		Images:   append(slices.Clone(images), e.savedImages()...),
		Sizes:    cloud.Sizes(q),
		Networks: slices.Clone(networks),
		Keys:     keys,
		Quota:    q,
	}
}

func (e *Engine) Offer(ctx context.Context) (cloud.Offer, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reap()
	return e.offer(), nil
}

func (e *Engine) Machines(ctx context.Context, group bool) ([]cloud.Machine, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reap()
	out := make([]cloud.Machine, 0, len(e.machines))
	for _, en := range e.machines {
		if group || en.machine.Owner == demoUser {
			out = append(out, e.view(en))
		}
	}
	slices.SortFunc(out, func(a, b cloud.Machine) int { return b.Created.Compare(a.Created) })
	return out, nil
}

func (e *Engine) Machine(ctx context.Context, id string) (cloud.Machine, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reap()
	en, ok := e.machines[id]
	if !ok {
		return cloud.Machine{}, fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	return e.view(en), nil
}

func (e *Engine) Create(ctx context.Context, spec cloud.Spec) (cloud.Machine, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reap()
	if err := cloud.Validate(spec, e.offer()); err != nil {
		return cloud.Machine{}, err
	}
	return e.view(e.add(spec)), nil
}

func (e *Engine) Stop(ctx context.Context, id string) error {
	return e.power(id, cloud.CanStop, func(en *entry) { en.stopAt = e.now() })
}

func (e *Engine) Start(ctx context.Context, id string) error {
	return e.power(id, cloud.CanStart, func(en *entry) { en.startAt = e.now() })
}

func (e *Engine) power(id string, allowed func(cloud.Status) error, apply func(*entry)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	m := e.view(en)
	if err := cloud.NotBusy(m); err != nil {
		return err
	}
	if err := allowed(m.Status); err != nil {
		return err
	}
	apply(en)
	return nil
}

func (e *Engine) AddDisk(ctx context.Context, id string, sizeGB int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	if err := cloud.CanChangeDisks(e.view(en).Status); err != nil {
		return err
	}
	if err := cloud.ValidateDisk(sizeGB, e.quota()); err != nil {
		return err
	}
	en.nextDisk++
	en.disks = append(en.disks, cloud.Disk{
		ID:        strconv.Itoa(en.nextDisk),
		Name:      fmt.Sprintf("data-%d", en.nextDisk),
		SizeMB:    sizeGB * 1024,
		Removable: true,
		Device:    "/dev/vd" + string(rune('a'+len(en.disks)+1)),
	})
	return nil
}

func (e *Engine) RemoveDisk(ctx context.Context, id, diskID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	if err := cloud.CanChangeDisks(e.view(en).Status); err != nil {
		return err
	}
	if diskID == "0" {
		return cloud.StateError{Message: "Only extra data disks can be removed, not the root disk."}
	}
	for i, d := range en.disks {
		if d.ID == diskID {
			en.disks = append(en.disks[:i], en.disks[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("%w: %s", cloud.ErrDiskNotFound, diskID)
}

func (e *Engine) Resize(ctx context.Context, id string, cpu, memoryMB int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	m := e.view(en)
	size, err := cloud.ValidateResize(m, cloud.ImageByID(e.offer(), en.imageID), e.quota(), cpu, memoryMB)
	if err != nil {
		return err
	}
	en.machine.CPU, en.machine.MemoryMB = size.CPU, size.MemoryMB
	if m.Status == cloud.StatusRunning {
		en.stopAt = e.now()
		en.startAt = e.now().Add(3 * time.Second)
		en.busyUntil, en.busyWith = e.now().Add(7*time.Second), "Resizing"
	}
	return nil
}

func (e *Engine) SaveImage(ctx context.Context, id, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	m := e.view(en)
	if err := cloud.CanSaveImage(m, e.quota()); err != nil {
		return err
	}
	name, err := cloud.SavedImageName(name, m, e.now())
	if err != nil {
		return err
	}
	src := cloud.ImageByID(e.offer(), en.imageID)
	e.nextImg++
	if e.savedAt == nil {
		e.savedAt = map[string]time.Time{}
	}
	e.savedAt[fmt.Sprintf("saved-%d", e.nextImg)] = e.now()
	e.saved = append(e.saved, cloud.Image{
		ID:          fmt.Sprintf("saved-%d", e.nextImg),
		Name:        name,
		Description: "Saved from " + m.Name,
		User:        src.User,
		CPU:         m.CPU,
		MemoryMB:    m.MemoryMB,
		Kind:        src.Kind,
		Usable:      true,
		Limits:      src.Limits,
		SavedFrom:   m.Name,
		SizeMB:      cloud.RootDiskMB(m),
		Deletable:   true,
	})
	en.busyUntil, en.busyWith = e.now().Add(3*time.Second), "Saving an image"
	return nil
}

func (e *Engine) ImportImage(ctx context.Context, spec cloud.ImportSpec) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := cloud.ValidateImport(spec, cloud.ImportFromURL, e.offer()); err != nil {
		return err
	}
	e.nextImg++
	id := fmt.Sprintf("imported-%d", e.nextImg)
	if e.savedAt == nil {
		e.savedAt = map[string]time.Time{}
	}
	e.savedAt[id] = e.now().Add(5 * time.Second)
	e.saved = append(e.saved, cloud.Image{
		ID:           id,
		Name:         spec.Name,
		Description:  "Imported from " + spec.URL,
		User:         spec.User,
		CPU:          1,
		MemoryMB:     1024,
		Kind:         cloud.KindVM,
		Usable:       true,
		Limits:       vmLimits(2252),
		ImportedFrom: spec.URL,
		SizeMB:       2252,
		Deletable:    true,
	})
	return nil
}

func (e *Engine) savedImages() []cloud.Image {
	out := slices.Clone(e.saved)
	for i, img := range out {
		if e.now().Sub(e.savedAt[img.ID]) < 3*time.Second {
			out[i].Usable, out[i].Problem = false, "Still being saved. It can be used once its disk is copied."
			if img.ImportedFrom != "" {
				out[i].Problem = "Still downloading. It can be used once the provider has fetched it."
			}
		}
	}
	return out
}

func (e *Engine) DeleteImage(ctx context.Context, imageID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := cloud.SavedImageFor(e.offer(), imageID); err != nil {
		return err
	}
	for _, en := range e.machines {
		if en.imageID == imageID && en.deletedAt.IsZero() {
			return cloud.StateError{Message: "Machines made from this image still use it, such as " + en.machine.Name + ". Delete them first."}
		}
	}
	for i, img := range e.saved {
		if img.ID == imageID {
			e.saved = append(e.saved[:i], e.saved[i+1:]...)
		}
	}
	return nil
}

func (e *Engine) SaveRestorePoint(ctx context.Context, id, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	m := e.view(en)
	if err := cloud.CanSaveRestorePoint(m, e.quota()); err != nil {
		return err
	}
	name, err := cloud.RestorePointName(name, m, e.now())
	if err != nil {
		return err
	}
	en.points = append(en.points, cloud.RestorePoint{ID: strconv.Itoa(en.nextPoint), Name: name, Created: e.now()})
	en.nextPoint++
	en.busyUntil, en.busyWith = e.now().Add(2*time.Second), "Saving a restore point"
	return nil
}

func (e *Engine) Restore(ctx context.Context, id, restorePointID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	m := e.view(en)
	if _, err := cloud.FindRestorePoint(m, restorePointID); err != nil {
		return err
	}
	if err := cloud.CanRestore(m); err != nil {
		return err
	}
	en.busyUntil, en.busyWith = e.now().Add(3*time.Second), "Restoring"
	return nil
}

func (e *Engine) DeleteRestorePoint(ctx context.Context, id, restorePointID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	m := e.view(en)
	if _, err := cloud.FindRestorePoint(m, restorePointID); err != nil {
		return err
	}
	if err := cloud.CanDeleteRestorePoint(m); err != nil {
		return err
	}
	for i, rp := range en.points {
		if rp.ID == restorePointID {
			en.points = append(en.points[:i], en.points[i+1:]...)
		}
	}
	return nil
}

func (e *Engine) Delete(ctx context.Context, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, ok := e.machines[id]
	if !ok {
		return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	if en.deletedAt.IsZero() {
		en.deletedAt = e.now()
	}
	return nil
}
