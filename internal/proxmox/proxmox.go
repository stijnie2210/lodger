package proxmox

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type Config struct {
	Endpoint       string
	TokenFile      string
	ServerCertFile string
	Pool           string
	Home           string
	Log            *slog.Logger
}

type Engine struct {
	c       *client
	pool    string
	home    string
	log     *slog.Logger
	version string

	mu      sync.Mutex
	pending map[int]*pendingState
	fresh   map[int]time.Time
}

var ErrMissingConfig = errors.New("proxmox needs -endpoint, -pool and -auth (a file with your API token)")

const (
	taskTimeout = 20 * time.Minute
	freshFor    = time.Minute
)

func New(ctx context.Context, cfg Config) (*Engine, error) {
	if cfg.Endpoint == "" || cfg.Pool == "" || cfg.TokenFile == "" {
		return nil, ErrMissingConfig
	}
	rawToken, err := os.ReadFile(cfg.TokenFile)
	if err != nil {
		return nil, fmt.Errorf("reading the API token: %w", err)
	}
	token, err := parseToken(string(rawToken))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", cfg.TokenFile, err)
	}
	var pinned *x509.Certificate
	if cfg.ServerCertFile != "" {
		pemData, err := os.ReadFile(cfg.ServerCertFile)
		if err != nil {
			return nil, fmt.Errorf("reading the server certificate: %w", err)
		}
		if pinned, err = pinnedCert(pemData); err != nil {
			return nil, fmt.Errorf("%s: %w", cfg.ServerCertFile, err)
		}
	}
	c, err := newClient(cfg.Endpoint, token, pinned)
	if err != nil {
		return nil, err
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := c.get(ctx, "/version", nil, &version); err != nil {
		return nil, fmt.Errorf("connecting to Proxmox at %s: %w", cfg.Endpoint, err)
	}
	if err := c.get(ctx, "/pools/"+url.PathEscape(cfg.Pool), nil, &pool{}); err != nil {
		if isStatus(err, http.StatusForbidden) {
			return nil, fmt.Errorf("the API token can't read pool %s; your provider has to give it Pool.Audit there (%w)", cfg.Pool, err)
		}
		return nil, fmt.Errorf("reading pool %s: %w", cfg.Pool, err)
	}
	logger := cfg.Log
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		c:       c,
		pool:    cfg.Pool,
		home:    cfg.Home,
		log:     logger,
		version: version.Version,
		pending: map[int]*pendingState{},
		fresh:   map[int]time.Time{},
	}, nil
}

func (e *Engine) Version() string { return e.version }

func (e *Engine) Info(ctx context.Context) cloud.EngineInfo {
	return cloud.EngineInfo{Name: "Proxmox VE", ScopeKind: "pool", Scope: e.pool}
}

func (e *Engine) resources(ctx context.Context) ([]resource, error) {
	var out []resource
	if err := e.c.get(ctx, "/cluster/resources", url.Values{"type": {"vm"}}, &out); err != nil {
		return nil, fmt.Errorf("listing machines: %w", err)
	}
	return out, nil
}

func (e *Engine) config(ctx context.Context, r resource) (vmConfig, error) {
	var cfg vmConfig
	if err := e.c.get(ctx, vmPath(r.Node, r.VMID)+"/config", nil, &cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (e *Engine) poolInfo(ctx context.Context) (pool, error) {
	var p pool
	if err := e.c.get(ctx, "/pools/"+url.PathEscape(e.pool), nil, &p); err != nil {
		return pool{}, fmt.Errorf("reading pool %s: %w", e.pool, err)
	}
	return p, nil
}

type target struct {
	storage string
	plugin  string
}

func storageOf(p pool) (target, bool) {
	for _, m := range p.Members {
		if m.Type == "storage" && strings.Contains(m.Content, "images") {
			return target{storage: m.Storage, plugin: m.PluginType}, true
		}
	}
	return target{}, false
}

func (e *Engine) networks(ctx context.Context, p pool) []cloud.Network {
	seen := map[string]bool{}
	var names []string
	add := func(n string) {
		if n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, m := range p.Members {
		add(vnetOf(m))
	}
	var vnets []struct {
		VNet string `json:"vnet"`
	}
	if err := e.c.get(ctx, "/cluster/sdn/vnets", nil, &vnets); err == nil {
		for _, v := range vnets {
			add(v.VNet)
		}
	}
	sort.Strings(names)
	out := make([]cloud.Network, 0, len(names))
	for _, n := range names {
		var subnets []subnet
		if err := e.c.get(ctx, "/cluster/sdn/vnets/"+url.PathEscape(n)+"/subnets", nil, &subnets); err != nil {
			out = append(out, cloud.Network{ID: n, Name: n, Reach: cloud.ReachPrivate, FreeIPs: cloud.UnknownFreeIPs, Usable: true})
			continue
		}
		out = append(out, network(n, subnets))
	}
	return out
}

func (e *Engine) Offer(ctx context.Context) (cloud.Offer, error) {
	res, err := e.resources(ctx)
	if err != nil {
		return cloud.Offer{}, err
	}
	e.mu.Lock()
	for i, r := range res {
		if at, ok := e.fresh[r.VMID]; ok {
			if r.Template == 1 || time.Since(at) > freshFor {
				delete(e.fresh, r.VMID)
			} else {
				res[i].Template = 1
			}
		}
	}
	e.mu.Unlock()
	configs := map[int]vmConfig{}
	for _, r := range res {
		if r.Type != "qemu" || r.Template != 1 {
			continue
		}
		if cfg, err := e.config(ctx, r); err == nil {
			configs[r.VMID] = cfg
		}
	}
	p, err := e.poolInfo(ctx)
	if err != nil {
		return cloud.Offer{}, err
	}
	o := cloud.Offer{
		Images:   images(res, configs, e.pool),
		Networks: e.networks(ctx, p),
		Keys:     cloud.LocalKeys(e.home),
		Quota:    usage(e.mine(res)),
	}
	if _, ok := storageOf(p); !ok {
		for i := range o.Images {
			o.Images[i].Usable = false
			o.Images[i].Problem = "Your pool has no storage for machine disks. Ask your provider to add one."
		}
	}
	o.Sizes = cloud.Sizes(o.Quota)
	return o, nil
}

func (e *Engine) pendingFor(id int) *pendingState {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p, ok := e.pending[id]; ok {
		snapshot := *p
		return &snapshot
	}
	return nil
}

func (e *Engine) ipam(ctx context.Context) []ipamEntry {
	var entries []ipamEntry
	if err := e.c.get(ctx, "/cluster/sdn/ipams/pve/status", nil, &entries); err != nil {
		return nil
	}
	return entries
}

func (e *Engine) current(ctx context.Context, r resource) resource {
	var live struct {
		Status string `json:"status"`
		Uptime int64  `json:"uptime"`
		Lock   string `json:"lock"`
	}
	if err := e.c.get(ctx, vmPath(r.Node, r.VMID)+"/status/current", nil, &live); err != nil || live.Status == "" {
		return r
	}
	r.Status, r.Uptime, r.Lock = live.Status, live.Uptime, live.Lock
	return r
}

func (e *Engine) observe(ctx context.Context, r resource, ipam []ipamEntry) observed {
	cfg, err := e.config(ctx, r)
	if err != nil {
		cfg = vmConfig{}
	}
	o := observed{cfg: cfg, ipam: ipamAddresses(ipam, r.VMID, macOf(cfg))}
	var snaps []snapshot
	if err := e.c.get(ctx, vmPath(r.Node, r.VMID)+"/snapshot", nil, &snaps); err == nil {
		o.snapshots = snaps
	}
	if r.Status != "running" || !agentEnabled(cfg) {
		return o
	}
	var answer struct {
		Result []agentInterface `json:"result"`
	}
	if err := e.c.get(ctx, vmPath(r.Node, r.VMID)+"/agent/network-get-interfaces", nil, &answer); err == nil {
		o.agentUp = true
		o.interfaces = answer.Result
	}
	return o
}

func (e *Engine) mine(res []resource) []resource {
	var out []resource
	for _, r := range res {
		if r.Type == "qemu" && r.Template == 0 && r.Pool == e.pool {
			out = append(out, r)
		}
	}
	return out
}

func (e *Engine) Machines(ctx context.Context, group bool) ([]cloud.Machine, error) {
	res, err := e.resources(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ipam := e.ipam(ctx)
	seen := map[int]bool{}
	out := []cloud.Machine{}
	for _, r := range e.mine(res) {
		seen[r.VMID] = true
		r = e.current(ctx, r)
		o := e.observe(ctx, r, ipam)
		if _, saving := savedFrom(o.cfg.str("description")); saving {
			continue
		}
		out = append(out, machine(r, o, e.pool, e.pendingFor(r.VMID), now))
	}
	e.mu.Lock()
	for id, p := range e.pending {
		if !seen[id] && (p.creating || p.createErr != "") {
			out = append(out, pendingMachine(id, e.pool, p))
		}
	}
	e.mu.Unlock()
	sort.SliceStable(out, func(a, b int) bool { return out[a].Created.After(out[b].Created) })
	return out, nil
}

func (e *Engine) find(ctx context.Context, id string) (resource, int, error) {
	vmid, err := strconv.Atoi(id)
	if err != nil || vmid <= 0 {
		return resource{}, 0, fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	res, err := e.resources(ctx)
	if err != nil {
		return resource{}, vmid, err
	}
	for _, r := range e.mine(res) {
		if r.VMID == vmid {
			return e.current(ctx, r), vmid, nil
		}
	}
	return resource{}, vmid, fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
}

func (e *Engine) Machine(ctx context.Context, id string) (cloud.Machine, error) {
	r, vmid, err := e.find(ctx, id)
	if err != nil {
		if errors.Is(err, cloud.ErrNotFound) && vmid > 0 {
			if p := e.pendingFor(vmid); p != nil && (p.creating || p.createErr != "") {
				return pendingMachine(vmid, e.pool, p), nil
			}
		}
		return cloud.Machine{}, err
	}
	o := e.observe(ctx, r, e.ipam(ctx))
	if _, saving := savedFrom(o.cfg.str("description")); saving {
		return cloud.Machine{}, fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
	}
	return machine(r, o, e.pool, e.pendingFor(vmid), time.Now()), nil
}

func (e *Engine) waitTask(ctx context.Context, node, upid string) error {
	if !strings.HasPrefix(upid, "UPID:") {
		return nil
	}
	path := "/nodes/" + url.PathEscape(node) + "/tasks/" + url.PathEscape(upid) + "/status"
	for {
		var st taskStatus
		if err := e.c.get(ctx, path, nil, &st); err != nil {
			return err
		}
		if st.Status == "stopped" {
			if st.ExitStatus == "OK" || strings.HasPrefix(st.ExitStatus, "WARNINGS") {
				return nil
			}
			return errors.New(st.ExitStatus)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (e *Engine) run(ctx context.Context, method, node, path string, form url.Values) error {
	var upid string
	var err error
	switch method {
	case http.MethodPost:
		err = e.c.post(ctx, path, form, &upid)
	case http.MethodPut:
		err = e.c.put(ctx, path, form, &upid)
	case http.MethodDelete:
		err = e.c.delete(ctx, path, form, &upid)
	}
	if err != nil {
		return err
	}
	return e.waitTask(ctx, node, upid)
}

func (e *Engine) Create(ctx context.Context, spec cloud.Spec) (cloud.Machine, error) {
	offer, err := e.Offer(ctx)
	if err != nil {
		return cloud.Machine{}, err
	}
	if err := cloud.Validate(spec, offer); err != nil {
		return cloud.Machine{}, err
	}
	res, err := e.resources(ctx)
	if err != nil {
		return cloud.Machine{}, err
	}
	for _, r := range e.mine(res) {
		if r.Name == spec.Name {
			return cloud.Machine{}, cloud.ValidationError{Field: "name", Message: "A machine with this name already exists in your pool."}
		}
	}
	img := cloud.ImageByID(offer, spec.ImageID)
	if img.ID == "" {
		return cloud.Machine{}, cloud.ValidationError{Field: "imageId", Message: "Pick an image you have access to."}
	}
	var tpl resource
	for _, r := range res {
		if strconv.Itoa(r.VMID) == img.ID && r.Template == 1 {
			tpl = r
		}
	}
	if tpl.VMID == 0 {
		return cloud.Machine{}, cloud.ValidationError{Field: "imageId", Message: "Pick an image you have access to."}
	}
	size, err := cloud.ResolveSize(spec, img)
	if err != nil {
		return cloud.Machine{}, err
	}
	key, _ := cloud.KeyByID(offer, spec.KeyID)
	p, err := e.poolInfo(ctx)
	if err != nil {
		return cloud.Machine{}, err
	}
	store, ok := storageOf(p)
	if !ok {
		return cloud.Machine{}, cloud.ValidationError{Field: "imageId", Message: "Your pool has no storage for machine disks. Ask your provider to add one."}
	}
	var next string
	if err := e.c.get(ctx, "/cluster/nextid", nil, &next); err != nil {
		return cloud.Machine{}, fmt.Errorf("finding a free machine ID: %w", err)
	}
	vmid, err := strconv.Atoi(next)
	if err != nil {
		return cloud.Machine{}, fmt.Errorf("Proxmox gave an unexpected machine ID %q", next)
	}

	pend := &pendingState{since: time.Now(), creating: true, node: tpl.Node, name: spec.Name, image: img.Name, imageID: img.ID, user: img.User, cpu: size.CPU, memoryMB: size.MemoryMB}
	e.mu.Lock()
	e.pending[vmid] = pend
	e.mu.Unlock()

	plan := build{at: pend.since, tpl: tpl, vmid: vmid, spec: spec, img: img, size: size, key: key.Public, store: store}
	go func() {
		bctx, cancel := context.WithTimeout(context.Background(), taskTimeout)
		defer cancel()
		err := e.build(bctx, plan)
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			e.log.Error("creating machine failed", "name", spec.Name, "vmid", vmid, "err", err)
			pend.creating = false
			pend.createErr = err.Error()
			return
		}
		delete(e.pending, vmid)
	}()

	return pendingMachine(vmid, e.pool, e.pendingFor(vmid)), nil
}

type build struct {
	at    time.Time
	tpl   resource
	vmid  int
	spec  cloud.Spec
	img   cloud.Image
	size  cloud.Size
	key   string
	store target
}

func (e *Engine) build(ctx context.Context, b build) error {
	node := b.tpl.Node
	clone := url.Values{
		"newid":   {strconv.Itoa(b.vmid)},
		"name":    {b.spec.Name},
		"pool":    {e.pool},
		"full":    {"1"},
		"storage": {b.store.storage},
	}
	if fileStorage(b.store.plugin) {
		clone.Set("format", "qcow2")
	}
	if err := e.run(ctx, http.MethodPost, node, vmPath(node, b.tpl.VMID)+"/clone", clone); err != nil {
		return fmt.Errorf("cloning %s: %w", b.img.Name, err)
	}
	var cfg vmConfig
	if err := e.c.get(ctx, vmPath(node, b.vmid)+"/config", nil, &cfg); err != nil {
		return fmt.Errorf("reading the new machine: %w", err)
	}
	set := url.Values{
		"cores":       {strconv.Itoa(b.size.CPU)},
		"sockets":     {"1"},
		"memory":      {strconv.Itoa(b.size.MemoryMB)},
		"sshkeys":     {encodeSSHKeys(strings.TrimSpace(b.key))},
		"ipconfig0":   {"ip=dhcp"},
		"net0":        {withBridge(cfg.str("net0"), b.spec.NetworkID)},
		"description": {imageNote(b.img, b.at)},
	}
	if err := e.run(ctx, http.MethodPut, node, vmPath(node, b.vmid)+"/config", set); err != nil {
		return fmt.Errorf("configuring the new machine: %w", err)
	}
	if b.size.DiskMB > b.img.SizeMB {
		resize := url.Values{"disk": {bootDisk(cfg)}, "size": {strconv.Itoa(b.size.DiskMB) + "M"}}
		if err := e.run(ctx, http.MethodPut, node, vmPath(node, b.vmid)+"/resize", resize); err != nil {
			return fmt.Errorf("growing the disk: %w", err)
		}
	}
	if err := e.run(ctx, http.MethodPost, node, vmPath(node, b.vmid)+"/status/start", nil); err != nil {
		return fmt.Errorf("starting the new machine: %w", err)
	}
	return nil
}

func (e *Engine) claim(ctx context.Context, id string, allowed func(cloud.Status) error, mark func(*pendingState)) (resource, *pendingState, error) {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return resource{}, nil, err
	}
	if err := cloud.NotBusy(m); err != nil {
		return resource{}, nil, err
	}
	if allowed != nil {
		if err := allowed(m.Status); err != nil {
			return resource{}, nil, err
		}
	}
	r, vmid, err := e.find(ctx, id)
	if err != nil {
		return resource{}, nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if p, ok := e.pending[vmid]; ok && p.busy() {
		return resource{}, nil, cloud.StateError{Message: "This machine is busy with something else. Try again in a moment."}
	}
	p := &pendingState{since: time.Now(), node: r.Node}
	mark(p)
	e.pending[vmid] = p
	return r, p, nil
}

func (e *Engine) finish(vmid int, p *pendingState, failure string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.log.Error(strings.TrimSuffix(failure, ": "), "vmid", vmid, "err", err)
		p.stopping, p.starting, p.deleting = false, false, false
		p.task = ""
		p.actionErr = failure + err.Error()
		return
	}
	delete(e.pending, vmid)
}

func (e *Engine) Stop(ctx context.Context, id string) error {
	r, p, err := e.claim(ctx, id, cloud.CanStop, func(p *pendingState) { p.stopping = true })
	if err != nil {
		return err
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := e.run(bctx, http.MethodPost, r.Node, vmPath(r.Node, r.VMID)+"/status/shutdown", url.Values{"timeout": {"60"}})
		e.finish(r.VMID, p, "Stopping failed: ", err)
	}()
	return nil
}

func (e *Engine) Start(ctx context.Context, id string) error {
	r, p, err := e.claim(ctx, id, cloud.CanStart, func(p *pendingState) { p.starting = true })
	if err != nil {
		return err
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := e.run(bctx, http.MethodPost, r.Node, vmPath(r.Node, r.VMID)+"/status/start", nil)
		e.finish(r.VMID, p, "Starting failed: ", err)
	}()
	return nil
}

func (e *Engine) Delete(ctx context.Context, id string) error {
	r, p, err := e.claim(ctx, id, nil, func(p *pendingState) { p.deleting = true })
	if err != nil {
		return err
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.Background(), taskTimeout)
		defer cancel()
		e.finish(r.VMID, p, "Deleting failed: ", e.remove(bctx, r, p))
	}()
	return nil
}

func (e *Engine) remove(ctx context.Context, r resource, p *pendingState) error {
	path := vmPath(r.Node, r.VMID)
	if r.Status == "running" {
		if err := e.run(ctx, http.MethodPost, r.Node, path+"/status/shutdown", url.Values{"timeout": {"60"}}); err != nil {
			e.log.Warn("machine didn't shut down, forcing it off to delete it", "vmid", r.VMID, "err", err)
			e.mu.Lock()
			p.task = cloud.ForcingOff
			e.mu.Unlock()
			if err := e.run(ctx, http.MethodPost, r.Node, path+"/status/stop", nil); err != nil {
				return fmt.Errorf("forcing it off: %w", err)
			}
		}
	}
	return e.run(ctx, http.MethodDelete, r.Node, path, url.Values{"purge": {"1"}, "destroy-unreferenced-disks": {"1"}})
}

func (e *Engine) during(ctx context.Context, id, task string, work func(context.Context, resource) error) error {
	r, p, err := e.claim(ctx, id, nil, func(p *pendingState) { p.task = task })
	if err != nil {
		return err
	}
	go func() {
		bctx, cancel := context.WithTimeout(context.Background(), taskTimeout)
		defer cancel()
		e.finish(r.VMID, p, task+" failed: ", work(bctx, r))
	}()
	return nil
}

func (e *Engine) AddDisk(ctx context.Context, id string, sizeGB int) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if err := cloud.CanChangeDisksOf(m); err != nil {
		return err
	}
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if err := cloud.ValidateDisk(sizeGB, offer.Quota); err != nil {
		return err
	}
	p, err := e.poolInfo(ctx)
	if err != nil {
		return err
	}
	store, ok := storageOf(p)
	if !ok {
		return cloud.StateError{Message: "Your pool has no storage for machine disks. Ask your provider to add one."}
	}
	r, _, err := e.find(ctx, id)
	if err != nil {
		return err
	}
	cfg, err := e.config(ctx, r)
	if err != nil {
		return err
	}
	key := nextDataDisk(cfg)
	if key == "" {
		return cloud.StateError{Message: "This machine has no free disk slot left."}
	}
	if err := e.run(ctx, http.MethodPut, r.Node, vmPath(r.Node, r.VMID)+"/config", url.Values{key: {diskSpec(store.storage, store.plugin, sizeGB)}}); err != nil {
		return fmt.Errorf("adding a disk to machine %s: %w", id, err)
	}
	return nil
}

func (e *Engine) RemoveDisk(ctx context.Context, id, diskID string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if err := cloud.CanChangeDisksOf(m); err != nil {
		return err
	}
	var disk cloud.Disk
	for _, d := range m.Disks {
		if d.ID == diskID {
			disk = d
		}
	}
	if disk.ID == "" {
		return fmt.Errorf("%w: %s", cloud.ErrDiskNotFound, diskID)
	}
	if !disk.Removable {
		return cloud.StateError{Message: "Only extra data disks can be removed, not the root disk."}
	}
	r, _, err := e.find(ctx, id)
	if err != nil {
		return err
	}
	path := vmPath(r.Node, r.VMID)
	cfg, err := e.config(ctx, r)
	if err != nil {
		return err
	}
	volume := volumeOf(cfg.str(diskID))
	for _, rp := range m.RestorePoints {
		var snapCfg vmConfig
		if err := e.c.get(ctx, path+"/snapshot/"+url.PathEscape(rp.ID)+"/config", nil, &snapCfg); err == nil && usesVolume(snapCfg, volume) {
			return cloud.StateError{Message: fmt.Sprintf("This disk is part of restore point %s. Delete the restore points that include it first.", rp.Name)}
		}
	}
	if err := e.run(ctx, http.MethodPut, r.Node, path+"/config", url.Values{"delete": {diskID}}); err != nil {
		return fmt.Errorf("removing disk %s from machine %s: %w", diskID, id, err)
	}
	after, err := e.config(ctx, r)
	if err != nil {
		return err
	}
	if usesVolume(after, volume) {
		_ = e.run(ctx, http.MethodPut, r.Node, path+"/config", url.Values{"revert": {diskID}})
		return cloud.StateError{Message: "The machine didn't let go of the disk. Stop it and remove the disk then."}
	}
	if unused := unusedKeyFor(after, volume); unused != "" {
		if err := e.run(ctx, http.MethodPut, r.Node, path+"/config", url.Values{"delete": {unused}}); err != nil {
			return fmt.Errorf("the disk is detached, but deleting it failed: %w", err)
		}
	}
	return nil
}

func sizeValues(size cloud.Size) url.Values {
	return url.Values{"cores": {strconv.Itoa(size.CPU)}, "sockets": {"1"}, "memory": {strconv.Itoa(size.MemoryMB)}}
}

func (e *Engine) Resize(ctx context.Context, id string, cpu, memoryMB int) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	size, err := cloud.ValidateResize(m, cloud.ImageByID(offer, m.ImageID), offer.Quota, cpu, memoryMB)
	if err != nil {
		return err
	}
	if m.Status == cloud.StatusStopped {
		r, _, err := e.find(ctx, id)
		if err != nil {
			return err
		}
		if err := e.run(ctx, http.MethodPut, r.Node, vmPath(r.Node, r.VMID)+"/config", sizeValues(size)); err != nil {
			return fmt.Errorf("resizing machine %s: %w", id, err)
		}
		return nil
	}
	return e.during(ctx, id, "Resizing", func(bctx context.Context, r resource) error {
		path := vmPath(r.Node, r.VMID)
		if err := e.run(bctx, http.MethodPost, r.Node, path+"/status/shutdown", url.Values{"timeout": {"120"}}); err != nil {
			return fmt.Errorf("the machine didn't shut down, so it wasn't resized: %w", err)
		}
		if err := e.run(bctx, http.MethodPut, r.Node, path+"/config", sizeValues(size)); err != nil {
			_ = e.run(bctx, http.MethodPost, r.Node, path+"/status/start", nil)
			return err
		}
		return e.run(bctx, http.MethodPost, r.Node, path+"/status/start", nil)
	})
}

func (e *Engine) SaveRestorePoint(ctx context.Context, id, name string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if m.RestorePointsOff != "" {
		return cloud.StateError{Message: m.RestorePointsOff}
	}
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if err := cloud.CanSaveRestorePoint(m, offer.Quota); err != nil {
		return err
	}
	now := time.Now()
	name, err = cloud.RestorePointName(name, m, now)
	if err != nil {
		return err
	}
	snap := snapshotName(now, m.RestorePoints)
	return e.during(ctx, id, "Saving a restore point", func(bctx context.Context, r resource) error {
		return e.run(bctx, http.MethodPost, r.Node, vmPath(r.Node, r.VMID)+"/snapshot", url.Values{"snapname": {snap}, "description": {name}, "vmstate": {"0"}})
	})
}

func (e *Engine) Restore(ctx context.Context, id, restorePointID string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if _, err := cloud.FindRestorePoint(m, restorePointID); err != nil {
		return err
	}
	if err := cloud.CanRestore(m); err != nil {
		return err
	}
	r, _, err := e.find(ctx, id)
	if err != nil {
		return err
	}
	path := vmPath(r.Node, r.VMID)
	cfg, err := e.config(ctx, r)
	if err != nil {
		return err
	}
	var snapCfg vmConfig
	if err := e.c.get(ctx, path+"/snapshot/"+url.PathEscape(restorePointID)+"/config", nil, &snapCfg); err != nil {
		return fmt.Errorf("reading restore point %s: %w", restorePointID, err)
	}
	if !sameDisks(cfg, snapCfg) {
		return cloud.StateError{Message: "Disks were added or removed since this restore point. Proxmox restores the whole machine, which would undo that, so Lodger won't restore it."}
	}
	size := cloud.Size{CPU: cpuOf(cfg), MemoryMB: cfg.int("memory", m.MemoryMB)}
	return e.during(ctx, id, "Restoring", func(bctx context.Context, r resource) error {
		if err := e.run(bctx, http.MethodPost, r.Node, path+"/snapshot/"+url.PathEscape(restorePointID)+"/rollback", url.Values{"start": {"0"}}); err != nil {
			return err
		}
		after, err := e.config(bctx, r)
		if err != nil {
			return fmt.Errorf("restored, but couldn't read the machine afterwards: %w", err)
		}
		if cpuOf(after) == size.CPU && after.int("memory", 0) == size.MemoryMB {
			return nil
		}
		if err := e.run(bctx, http.MethodPut, r.Node, path+"/config", sizeValues(size)); err != nil {
			return fmt.Errorf("restored, but couldn't put its CPU and memory back: %w", err)
		}
		return nil
	})
}

func (e *Engine) DeleteRestorePoint(ctx context.Context, id, restorePointID string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if _, err := cloud.FindRestorePoint(m, restorePointID); err != nil {
		return err
	}
	if err := cloud.CanDeleteRestorePoint(m); err != nil {
		return err
	}
	return e.during(ctx, id, "Deleting a restore point", func(bctx context.Context, r resource) error {
		return e.run(bctx, http.MethodDelete, r.Node, vmPath(r.Node, r.VMID)+"/snapshot/"+url.PathEscape(restorePointID), nil)
	})
}

func (e *Engine) SaveImage(ctx context.Context, id, name string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if err := cloud.CanSaveImage(m, offer.Quota); err != nil {
		return err
	}
	now := time.Now()
	name, err = cloud.SavedImageName(name, m, now)
	if err != nil {
		return err
	}
	for _, img := range offer.Images {
		if img.Name == name {
			return cloud.ValidationError{Field: "name", Message: "There's already an image with that name."}
		}
	}
	p, err := e.poolInfo(ctx)
	if err != nil {
		return err
	}
	store, ok := storageOf(p)
	if !ok {
		return cloud.StateError{Message: "Your pool has no storage for machine disks. Ask your provider to add one."}
	}
	var next string
	if err := e.c.get(ctx, "/cluster/nextid", nil, &next); err != nil {
		return fmt.Errorf("finding a free ID for the image: %w", err)
	}
	newID, err := strconv.Atoi(next)
	if err != nil {
		return fmt.Errorf("Proxmox gave an unexpected ID %q", next)
	}
	return e.during(ctx, id, "Saving as an image", func(bctx context.Context, r resource) error {
		clone := url.Values{
			"newid":       {strconv.Itoa(newID)},
			"name":        {name},
			"pool":        {e.pool},
			"full":        {"1"},
			"storage":     {store.storage},
			"description": {savedNote(m.Name, now)},
		}
		if fileStorage(store.plugin) {
			clone.Set("format", "qcow2")
		}
		if err := e.run(bctx, http.MethodPost, r.Node, vmPath(r.Node, r.VMID)+"/clone", clone); err != nil {
			return fmt.Errorf("copying the machine: %w", err)
		}
		path := vmPath(r.Node, newID)
		cleanUp := func(cause error) error {
			_ = e.run(context.Background(), http.MethodDelete, r.Node, path, url.Values{"purge": {"1"}, "destroy-unreferenced-disks": {"1"}})
			return cause
		}
		cfg, err := e.config(bctx, resource{Node: r.Node, VMID: newID})
		if err != nil {
			return cleanUp(err)
		}
		drop := dataDisks(cfg)
		if cfg.str("sshkeys") != "" {
			drop = append(drop, "sshkeys")
		}
		if len(drop) > 0 {
			if err := e.run(bctx, http.MethodPut, r.Node, path+"/config", url.Values{"delete": {strings.Join(drop, ",")}}); err != nil {
				return cleanUp(fmt.Errorf("leaving out the data disks: %w", err))
			}
			after, err := e.config(bctx, resource{Node: r.Node, VMID: newID})
			if err != nil {
				return cleanUp(err)
			}
			var unused []string
			for k := range after {
				if strings.HasPrefix(k, "unused") {
					unused = append(unused, k)
				}
			}
			if len(unused) > 0 {
				if err := e.run(bctx, http.MethodPut, r.Node, path+"/config", url.Values{"delete": {strings.Join(sortedStrings(unused), ",")}}); err != nil {
					return cleanUp(fmt.Errorf("deleting the copies of the data disks: %w", err))
				}
			}
		}
		if err := e.run(bctx, http.MethodPost, r.Node, path+"/template", nil); err != nil {
			return cleanUp(fmt.Errorf("turning the copy into an image: %w", err))
		}
		e.mu.Lock()
		e.fresh[newID] = time.Now()
		e.mu.Unlock()
		return nil
	})
}

func (e *Engine) DeleteImage(ctx context.Context, imageID string) error {
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if _, err := cloud.SavedImageFor(offer, imageID); err != nil {
		return err
	}
	res, err := e.resources(ctx)
	if err != nil {
		return err
	}
	for _, r := range res {
		if strconv.Itoa(r.VMID) == imageID && r.Template == 1 && r.Pool == e.pool {
			if err := e.run(ctx, http.MethodDelete, r.Node, vmPath(r.Node, r.VMID), url.Values{"purge": {"1"}, "destroy-unreferenced-disks": {"1"}}); err != nil {
				return fmt.Errorf("deleting image %s: %w", imageID, err)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: %s", cloud.ErrImageNotFound, imageID)
}

func (e *Engine) ImportImage(ctx context.Context, spec cloud.ImportSpec) error {
	return cloud.StateError{Message: notYet}
}
