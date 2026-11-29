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
}

var ErrMissingConfig = errors.New("proxmox needs -endpoint, -pool and -auth (a file with your API token)")

const taskTimeout = 20 * time.Minute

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
		Images:   images(res, configs),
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

func (e *Engine) observe(ctx context.Context, r resource) observed {
	cfg, err := e.config(ctx, r)
	if err != nil {
		cfg = vmConfig{}
	}
	o := observed{cfg: cfg}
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
	seen := map[int]bool{}
	out := []cloud.Machine{}
	for _, r := range e.mine(res) {
		seen[r.VMID] = true
		out = append(out, machine(r, e.observe(ctx, r), e.pool, e.pendingFor(r.VMID), now))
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
			return r, vmid, nil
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
	return machine(r, e.observe(ctx, r), e.pool, e.pendingFor(vmid), time.Now()), nil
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

func fileStorage(plugin string) bool {
	switch plugin {
	case "dir", "nfs", "cifs", "glusterfs", "cephfs":
		return true
	}
	return false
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

func (e *Engine) AddDisk(ctx context.Context, id string, sizeGB int) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) RemoveDisk(ctx context.Context, id, diskID string) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) SaveRestorePoint(ctx context.Context, id, name string) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) Restore(ctx context.Context, id, restorePointID string) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) DeleteRestorePoint(ctx context.Context, id, restorePointID string) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) Resize(ctx context.Context, id string, cpu, memoryMB int) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) SaveImage(ctx context.Context, id, name string) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) DeleteImage(ctx context.Context, imageID string) error {
	return cloud.StateError{Message: notYet}
}

func (e *Engine) ImportImage(ctx context.Context, spec cloud.ImportSpec) error {
	return cloud.StateError{Message: notYet}
}
