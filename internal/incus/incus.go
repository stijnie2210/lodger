package incus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	incus "github.com/lxc/incus/v6/client"
	"github.com/lxc/incus/v6/shared/api"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type Config struct {
	Endpoint       string
	Project        string
	CertFile       string
	KeyFile        string
	ServerCertFile string
	Home           string
	Log            *slog.Logger
}

type Engine struct {
	client  incus.InstanceServer
	project string
	home    string
	log     *slog.Logger
	version string

	mu      sync.Mutex
	pending map[string]*pendingState

	projectAt  time.Time
	projectOff string
	inits      map[string]string
	imports    map[string]*importState
	waiting    map[string]bool
}

var ErrMissingConfig = errors.New("incus needs -endpoint, -project, -cert, -key and -server-cert")

func New(cfg Config) (*Engine, error) {
	if cfg.Endpoint == "" || cfg.Project == "" || cfg.CertFile == "" || cfg.KeyFile == "" || cfg.ServerCertFile == "" {
		return nil, ErrMissingConfig
	}
	read := func(path, what string) (string, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", what, err)
		}
		return string(b), nil
	}
	cert, err := read(cfg.CertFile, "client certificate")
	if err != nil {
		return nil, err
	}
	key, err := read(cfg.KeyFile, "client key")
	if err != nil {
		return nil, err
	}
	server, err := read(cfg.ServerCertFile, "server certificate")
	if err != nil {
		return nil, err
	}
	c, err := incus.ConnectIncus(cfg.Endpoint, &incus.ConnectionArgs{
		TLSClientCert: cert,
		TLSClientKey:  key,
		TLSServerCert: server,
		UserAgent:     "lodger",
	})
	if err != nil {
		return nil, fmt.Errorf("connecting to Incus at %s: %w", cfg.Endpoint, err)
	}
	info, _, err := c.GetServer()
	if err != nil {
		return nil, fmt.Errorf("reading Incus server info: %w", err)
	}
	if info.Auth != "trusted" {
		return nil, fmt.Errorf("Incus at %s doesn't trust this client certificate", cfg.Endpoint)
	}
	logger := cfg.Log
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		client:  c.UseProject(cfg.Project),
		project: cfg.Project,
		home:    cfg.Home,
		log:     logger,
		version: info.Environment.ServerVersion,
		pending: map[string]*pendingState{},
		inits:   map[string]string{},
		waiting: map[string]bool{},
	}, nil
}

func (e *Engine) Info(ctx context.Context) cloud.EngineInfo {
	return cloud.EngineInfo{Name: "Incus", ScopeKind: "project", Scope: e.project, Owners: false, Import: cloud.ImportFromImageServer}
}

func (e *Engine) Version() string { return e.version }

func (e *Engine) storage() storage {
	profile, _, err := e.client.GetProfile("default")
	if err != nil {
		return storage{}
	}
	pool := profile.Devices["root"]["pool"]
	if pool == "" {
		return storage{}
	}
	st := storage{pool: pool}
	if p, _, err := e.client.GetStoragePool(pool); err == nil {
		st.driver = p.Driver
	}
	return st
}

func (e *Engine) Offer(ctx context.Context) (cloud.Offer, error) {
	imgs, err := e.client.GetImages()
	if err != nil {
		return cloud.Offer{}, fmt.Errorf("listing images: %w", err)
	}
	nets, err := e.client.GetNetworks()
	if err != nil {
		return cloud.Offer{}, fmt.Errorf("listing networks: %w", err)
	}
	states := map[string]*api.NetworkState{}
	for _, n := range nets {
		if needsState(n) {
			if st, err := e.client.GetNetworkState(n.Name); err == nil {
				states[n.Name] = st
			}
		}
	}
	state, err := e.client.GetProjectState(e.project)
	if err != nil {
		return cloud.Offer{}, fmt.Errorf("reading project %s: %w", e.project, err)
	}
	e.mu.Lock()
	pending := pendingImages(e.imports, time.Now())
	e.mu.Unlock()
	o := cloud.Offer{
		Images:   append(images(imgs, e.storage()), pending...),
		Networks: networks(nets, states),
		Keys:     cloud.LocalKeys(e.home),
		Quota:    quota(state),
	}
	o.Sizes = cloud.Sizes(o.Quota)
	return o, nil
}

func (e *Engine) pendingFor(name string) *pendingState {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p, ok := e.pending[name]; ok {
		snapshot := *p
		return &snapshot
	}
	return nil
}

func (e *Engine) Machines(ctx context.Context, group bool) ([]cloud.Machine, error) {
	list, err := e.client.GetInstancesFull(api.InstanceTypeAny)
	if err != nil {
		return nil, fmt.Errorf("listing instances: %w", err)
	}
	seen := map[string]bool{}
	out := make([]cloud.Machine, 0, len(list))
	for _, inst := range list {
		seen[inst.Name] = true
		out = append(out, machine(inst, e.project, e.pendingFor(inst.Name), e.cloudInit(ctx, inst.Instance)))
	}
	e.mu.Lock()
	for name, p := range e.pending {
		if !seen[name] && (p.creating || p.createErr != "") {
			out = append(out, pendingMachine(name, e.project, p))
		}
	}
	e.mu.Unlock()
	sort.SliceStable(out, func(a, b int) bool { return out[a].Created.After(out[b].Created) })
	return out, nil
}

func (e *Engine) Machine(ctx context.Context, id string) (cloud.Machine, error) {
	inst, _, err := e.client.GetInstanceFull(id)
	if err != nil {
		if api.StatusErrorCheck(err, http.StatusNotFound) {
			if p := e.pendingFor(id); p != nil && (p.creating || p.createErr != "") {
				return pendingMachine(id, e.project, p), nil
			}
			return cloud.Machine{}, fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
		}
		return cloud.Machine{}, err
	}
	m := machine(*inst, e.project, e.pendingFor(id), e.cloudInit(ctx, inst.Instance))
	m.RestorePointsOff = e.restorePointsOff()
	return m, nil
}

func (e *Engine) cloudInit(ctx context.Context, inst api.Instance) string {
	if inst.Config[loginKey] == "" {
		return initUnknown
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if state, ok := e.inits[inst.Name]; ok {
		return state
	}
	if e.waiting[inst.Name] {
		return initRunning
	}
	if inst.Status != "Running" {
		return initUnknown
	}
	e.waiting[inst.Name] = true
	go e.waitForCloudInit(inst.Name)
	return initRunning
}

const cloudInitDeadline = 20 * time.Minute

func (e *Engine) forgetBoot(name string) {
	e.mu.Lock()
	delete(e.inits, name)
	e.mu.Unlock()
}

func (e *Engine) waitForCloudInit(name string) {
	defer func() {
		e.mu.Lock()
		delete(e.waiting, name)
		e.mu.Unlock()
	}()
	deadline := time.Now().Add(cloudInitDeadline)
	for time.Now().Before(deadline) {
		out, code, err := e.exec(name, []string{"cloud-init", "status", "--wait"}, time.Until(deadline))
		if err == nil {
			if state, final := waitResult(out, code); final {
				e.mu.Lock()
				e.inits[name] = state
				e.mu.Unlock()
				return
			}
		} else if api.StatusErrorCheck(err, http.StatusNotFound) {
			return
		}
		time.Sleep(3 * time.Second)
	}
	e.log.Warn("cloud-init did not finish in time", "name", name, "after", cloudInitDeadline)
	e.mu.Lock()
	e.inits[name] = initTimeout
	e.mu.Unlock()
}

func (e *Engine) exec(name string, cmd []string, timeout time.Duration) (string, int, error) {
	var out bytes.Buffer
	done := make(chan bool)
	op, err := e.client.ExecInstance(name, api.InstanceExecPost{Command: cmd, WaitForWS: true},
		&incus.InstanceExecArgs{Stdout: &out, Stderr: &out, DataDone: done})
	if err != nil {
		return "", -1, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := op.WaitContext(ctx); err != nil {
		return "", -1, err
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
	code := -1
	if v, ok := op.Get().Metadata["return"].(float64); ok {
		code = int(v)
	}
	return out.String(), code, nil
}

func (e *Engine) Create(ctx context.Context, spec cloud.Spec) (cloud.Machine, error) {
	offer, err := e.Offer(ctx)
	if err != nil {
		return cloud.Machine{}, err
	}
	if err := cloud.Validate(spec, offer); err != nil {
		return cloud.Machine{}, err
	}
	if _, _, err := e.client.GetInstance(spec.Name); err == nil {
		return cloud.Machine{}, cloud.ValidationError{Field: "name", Message: "A machine with this name already exists in your project."}
	}
	var img cloud.Image
	for _, i := range offer.Images {
		if i.ID == spec.ImageID {
			img = i
		}
	}
	full, _, err := e.client.GetImage(img.ID)
	if err != nil {
		return cloud.Machine{}, fmt.Errorf("reading image: %w", err)
	}
	size, err := cloud.ResolveSize(spec, img)
	if err != nil {
		return cloud.Machine{}, err
	}
	key, _ := cloud.KeyByID(offer, spec.KeyID)
	req, err := instancesPost(spec, img, full.Type, size, key.Public, e.storage().pool)
	if err != nil {
		return cloud.Machine{}, err
	}
	op, err := e.client.CreateInstance(req)
	if err != nil {
		return cloud.Machine{}, fmt.Errorf("creating machine: %w", err)
	}

	p := &pendingState{since: time.Now(), creating: true}
	e.mu.Lock()
	e.pending[spec.Name] = p
	e.mu.Unlock()

	reset := needsMachineIDReset(img, full.Type)
	go func() {
		err := op.Wait()
		if err == nil && reset {
			err = e.freshIdentityThenStart(spec.Name)
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			e.log.Error("creating machine failed", "name", spec.Name, "err", err)
			p.creating = false
			p.createErr = err.Error()
			return
		}
		delete(e.pending, spec.Name)
	}()

	return e.Machine(ctx, spec.Name)
}

func (e *Engine) freshIdentityThenStart(name string) error {
	err := e.client.CreateInstanceFile(name, "/etc/machine-id", incus.InstanceFileArgs{
		Content:   strings.NewReader(""),
		Mode:      0o444,
		Type:      "file",
		WriteMode: "overwrite",
	})
	if err != nil {
		e.log.Warn("couldn't clear the machine ID copied from the saved image", "name", name, "err", err)
	}
	op, err := e.client.UpdateInstanceState(name, api.InstanceStatePut{Action: "start", Timeout: -1}, "")
	if err == nil {
		err = op.Wait()
	}
	if err != nil {
		return fmt.Errorf("starting: %w", err)
	}
	return nil
}

func (e *Engine) Delete(ctx context.Context, id string) error {
	inst, _, err := e.client.GetInstance(id)
	if err != nil {
		if api.StatusErrorCheck(err, http.StatusNotFound) {
			e.mu.Lock()
			p, ok := e.pending[id]
			gone := ok && p.createErr != ""
			if gone {
				delete(e.pending, id)
			}
			e.mu.Unlock()
			if gone {
				return nil
			}
			return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
		}
		return err
	}

	e.mu.Lock()
	if p, ok := e.pending[id]; ok && p.busy() {
		e.mu.Unlock()
		return cloud.StateError{Message: "This machine is busy with something else. Try again in a moment."}
	}
	p := &pendingState{since: time.Now(), deleting: true}
	e.pending[id] = p
	e.mu.Unlock()

	running := inst.Status == "Running" || inst.Status == "Frozen"
	var kept []string
	for _, d := range disksOf(*inst) {
		if d.Kept {
			kept = append(kept, d.Name)
		}
	}
	volumes := lodgerVolumes(*inst)
	go func() {
		err := e.remove(id, running, kept, volumes, p)
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			e.log.Error("deleting machine failed", "name", id, "err", err)
			p.deleting, p.task = false, ""
			var serr cloud.StateError
			if errors.As(err, &serr) {
				p.actionErr = serr.Message
			} else {
				p.actionErr = "Deleting failed: " + err.Error()
			}
			return
		}
		delete(e.pending, id)
		delete(e.inits, id)
	}()
	return nil
}

func (p *pendingState) busy() bool {
	return p.creating || p.deleting || p.stopping || p.starting || p.task != ""
}

func (e *Engine) Stop(ctx context.Context, id string) error {
	return e.power(ctx, id, cloud.CanStop, "stop", func(p *pendingState) { p.stopping = true }, "Stopping failed: ")
}

func (e *Engine) Start(ctx context.Context, id string) error {
	return e.power(ctx, id, cloud.CanStart, "start", func(p *pendingState) { p.starting = true }, "Starting failed: ")
}

func (e *Engine) power(ctx context.Context, id string, allowed func(cloud.Status) error, action string, mark func(*pendingState), failure string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if err := cloud.NotBusy(m); err != nil {
		return err
	}
	if err := allowed(m.Status); err != nil {
		return err
	}
	e.mu.Lock()
	if p, ok := e.pending[id]; ok && p.busy() {
		e.mu.Unlock()
		return cloud.StateError{Message: "This machine is busy with something else. Try again in a moment."}
	}
	p := &pendingState{since: time.Now()}
	mark(p)
	e.pending[id] = p
	e.mu.Unlock()

	if action == "start" {
		e.forgetBoot(id)
	}
	go func() {
		op, err := e.client.UpdateInstanceState(id, api.InstanceStatePut{Action: action, Timeout: 60}, "")
		if err == nil {
			err = op.Wait()
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			e.log.Error("machine "+action+" failed", "name", id, "err", err)
			p.stopping, p.starting = false, false
			p.actionErr = failure + err.Error()
			return
		}
		delete(e.pending, id)
	}()
	return nil
}

func (e *Engine) remove(id string, running bool, kept []string, volumes []volumeRef, p *pendingState) error {
	stop := func(force bool) error {
		op, err := e.client.UpdateInstanceState(id, api.InstanceStatePut{Action: "stop", Timeout: 60, Force: force}, "")
		if err == nil {
			err = op.Wait()
		}
		return err
	}
	if running {
		if err := stop(false); err != nil {
			if len(kept) > 0 {
				return cloud.NotDeleted(id, kept)
			}
			e.log.Warn("machine didn't shut down, forcing it off to delete it", "name", id, "err", err)
			e.mu.Lock()
			p.task = cloud.ForcingOff
			e.mu.Unlock()
			if err := stop(true); err != nil {
				return fmt.Errorf("forcing it off: %w", err)
			}
		}
	}
	op, err := e.client.DeleteInstance(id)
	if err == nil {
		err = op.Wait()
	}
	if err != nil {
		return err
	}
	for _, v := range volumes {
		if err := e.client.DeleteStoragePoolVolume(v.pool, "custom", v.name); err != nil {
			e.log.Warn("couldn't delete the volume of an extra disk", "machine", id, "volume", v.name, "err", err)
		}
	}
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
	state, err := e.client.GetProjectState(e.project)
	if err != nil {
		return fmt.Errorf("reading project %s: %w", e.project, err)
	}
	if err := cloud.ValidateDisk(sizeGB, quota(state)); err != nil {
		return err
	}
	st := e.storage()
	if st.pool == "" {
		return cloud.StateError{Message: "Lodger can't see which storage your project uses, so it can't add a disk."}
	}
	inst, etag, err := e.client.GetInstance(id)
	if err != nil {
		return err
	}
	name := nextDataDisk(*inst)
	volume := inst.Name + "-" + name
	contentType, enforced := "filesystem", st.driver != "dir"
	if inst.Type == typeVM {
		contentType, enforced = "block", true
	}
	cfg := map[string]string{}
	if enforced {
		cfg["size"] = strconv.Itoa(sizeGB*1024) + "MiB"
	}
	if err := e.client.CreateStoragePoolVolume(st.pool, api.StorageVolumesPost{
		Name:             volume,
		Type:             "custom",
		ContentType:      contentType,
		StorageVolumePut: api.StorageVolumePut{Config: cfg, Description: "Extra disk for " + inst.Name + ", made by Lodger"},
	}); err != nil {
		return fmt.Errorf("creating the disk: %w", err)
	}

	put := inst.Writable()
	device := map[string]string{"type": "disk", "pool": st.pool, "source": volume}
	if inst.Type != typeVM {
		device["path"] = "/mnt/" + name
	}
	put.Devices[name] = device
	put.Config[diskKeyPrefix+name] = strconv.Itoa(sizeGB * 1024)
	if !enforced {
		put.Config[diskKeyPrefix+name+".enforced"] = "false"
	}
	if err := e.updateInstance(id, put, etag); err != nil {
		e.client.DeleteStoragePoolVolume(st.pool, "custom", volume)
		return fmt.Errorf("attaching the disk: %w", err)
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
	inst, etag, err := e.client.GetInstance(id)
	if err != nil {
		return err
	}
	if diskID == "root" {
		return cloud.StateError{Message: "Only extra data disks can be removed, not the root disk."}
	}
	d, ok := inst.Devices[diskID]
	if !ok {
		return fmt.Errorf("%w: %s", cloud.ErrDiskNotFound, diskID)
	}
	if !isDataDisk(diskID, d) {
		return cloud.StateError{Message: "Only extra data disks can be removed, not the root disk."}
	}
	put := inst.Writable()
	delete(put.Devices, diskID)
	delete(put.Config, diskKeyPrefix+diskID)
	delete(put.Config, diskKeyPrefix+diskID+".enforced")
	if err := e.updateInstance(id, put, etag); err != nil {
		return fmt.Errorf("detaching the disk: %w", err)
	}
	if err := e.client.DeleteStoragePoolVolume(d["pool"], "custom", d["source"]); err != nil {
		return fmt.Errorf("the disk is detached, but deleting it failed: %w", err)
	}
	return nil
}

const diskOnlyRestore = "instance_snapshot_disk_only_restore"

const projectRecheck = time.Minute

func (e *Engine) restorePointsOff() string {
	e.mu.Lock()
	at, off := e.projectAt, e.projectOff
	e.mu.Unlock()
	if !at.IsZero() && time.Since(at) < projectRecheck {
		return off
	}
	off = ""
	if p, _, err := e.client.GetProject(e.project); err == nil && snapshotsBlocked(p.Config) {
		off = snapshotsBlockedMessage
	}
	e.mu.Lock()
	e.projectAt, e.projectOff = time.Now(), off
	e.mu.Unlock()
	return off
}

func (e *Engine) during(id, task string, run func() error) error {
	e.mu.Lock()
	p, had := e.pending[id]
	if !had {
		p = &pendingState{since: time.Now()}
		e.pending[id] = p
	}
	p.task = task
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		p.task = ""
		if !had && !p.busy() && !p.disking && p.actionErr == "" && p.createErr == "" {
			delete(e.pending, id)
		}
		e.mu.Unlock()
	}()
	return run()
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
	inst, _, err := e.client.GetInstance(id)
	if err != nil {
		return err
	}
	if inst.Type != typeVM || m.Status == cloud.StatusStopped {
		return e.during(id, "Resizing", func() error { return e.applySize(id, size) })
	}
	e.mu.Lock()
	p, had := e.pending[id]
	if had && p.busy() {
		e.mu.Unlock()
		return cloud.StateError{Message: "This machine is busy with something else. Try again in a moment."}
	}
	if !had {
		p = &pendingState{since: time.Now()}
		e.pending[id] = p
	}
	p.task, p.actionErr = "Resizing", ""
	e.mu.Unlock()
	go func() {
		err := e.stopResizeStart(id, size)
		e.mu.Lock()
		defer e.mu.Unlock()
		p.task = ""
		if err != nil {
			e.log.Error("resize failed", "name", id, "err", err)
			p.actionErr = err.Error()
			return
		}
		if !p.busy() && !p.disking && p.createErr == "" {
			delete(e.pending, id)
		}
	}()
	return nil
}

func (e *Engine) background(id, task string, run func() error) error {
	e.mu.Lock()
	p, had := e.pending[id]
	if had && p.busy() {
		e.mu.Unlock()
		return cloud.StateError{Message: "This machine is busy with something else. Try again in a moment."}
	}
	if !had {
		p = &pendingState{since: time.Now()}
		e.pending[id] = p
	}
	p.task, p.actionErr = task, ""
	e.mu.Unlock()
	go func() {
		err := run()
		e.mu.Lock()
		defer e.mu.Unlock()
		p.task = ""
		if err != nil {
			e.log.Error(strings.ToLower(task)+" failed", "name", id, "err", err)
			p.actionErr = err.Error()
			return
		}
		if !p.busy() && !p.disking && p.createErr == "" {
			delete(e.pending, id)
		}
	}()
	return nil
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
	name, err = cloud.SavedImageName(name, m, time.Now())
	if err != nil {
		return err
	}
	for _, img := range offer.Images {
		if img.Name == name {
			return cloud.ValidationError{Field: "name", Message: "There's already an image with that name."}
		}
	}
	post := api.ImagesPost{
		Source:   &api.ImagesPostSource{Type: "instance", Name: id},
		ImagePut: api.ImagePut{Properties: map[string]string{"description": name, savedFromProperty: m.Name}},
		Aliases:  []api.ImageAlias{{Name: name, Description: "Saved from " + m.Name}},
	}
	return e.background(id, "Saving an image", func() error {
		op, err := e.client.CreateImage(post, nil)
		if err == nil {
			err = op.Wait()
		}
		if err != nil {
			return fmt.Errorf("Saving the image failed: %w", err)
		}
		return nil
	})
}

func (e *Engine) ImportImage(ctx context.Context, spec cloud.ImportSpec) error {
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if err := cloud.ValidateImport(spec, cloud.ImportFromImageServer, offer); err != nil {
		return err
	}
	imageType := "container"
	if spec.Kind == cloud.KindVM {
		imageType = typeVM
	}
	from := strings.TrimPrefix(cloud.DefaultImageServer, "https://") + "/" + spec.Alias
	e.mu.Lock()
	if e.imports == nil {
		e.imports = map[string]*importState{}
	}
	if s, ok := e.imports[spec.Name]; ok && s.err == "" {
		e.mu.Unlock()
		return cloud.ValidationError{Field: "name", Message: "An image with that name is already being imported."}
	}
	state := &importState{alias: from, kind: spec.Kind, since: time.Now()}
	e.imports[spec.Name] = state
	e.mu.Unlock()
	post := api.ImagesPost{
		Source: &api.ImagesPostSource{
			ImageSource: api.ImageSource{Server: cloud.DefaultImageServer, Protocol: "simplestreams", Alias: spec.Alias, ImageType: imageType},
			Type:        "image",
			Mode:        "pull",
		},
		Aliases: []api.ImageAlias{{Name: spec.Name, Description: "Imported from " + from}},
	}
	go func() {
		err := e.pullImage(post, spec.Name, from)
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			e.log.Error("importing image failed", "name", spec.Name, "err", err)
			state.err, state.since = err.Error(), time.Now()
			return
		}
		delete(e.imports, spec.Name)
	}()
	return nil
}

func (e *Engine) pullImage(post api.ImagesPost, name, from string) error {
	op, err := e.client.CreateImage(post, nil)
	if err == nil {
		err = op.Wait()
	}
	if err != nil {
		return err
	}
	alias, _, err := e.client.GetImageAlias(name)
	if err != nil {
		return fmt.Errorf("finding the imported image: %w", err)
	}
	img, etag, err := e.client.GetImage(alias.Target)
	if err != nil {
		return fmt.Errorf("reading the imported image: %w", err)
	}
	put := img.Writable()
	if put.Properties == nil {
		put.Properties = map[string]string{}
	}
	put.Properties[importedFromProperty] = from
	if err := e.client.UpdateImage(alias.Target, put, etag); err != nil {
		return fmt.Errorf("marking the imported image: %w", err)
	}
	return nil
}

func (e *Engine) DeleteImage(ctx context.Context, imageID string) error {
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if _, err := cloud.SavedImageFor(offer, imageID); err != nil {
		return err
	}
	if name, ok := strings.CutPrefix(imageID, pendingImagePrefix); ok {
		e.mu.Lock()
		delete(e.imports, name)
		e.mu.Unlock()
		return nil
	}
	op, err := e.client.DeleteImage(imageID)
	if err == nil {
		err = op.Wait()
	}
	if err != nil {
		return fmt.Errorf("deleting image %s: %w", imageID, err)
	}
	return nil
}

func (e *Engine) applySize(id string, size cloud.Size) error {
	inst, etag, err := e.client.GetInstance(id)
	if err != nil {
		return err
	}
	put := inst.Writable()
	maps.Copy(put.Config, sizeConfig(size))
	op, err := e.client.UpdateInstance(id, put, etag)
	if err == nil {
		err = op.Wait()
	}
	if err != nil {
		return fmt.Errorf("resizing %s: %w", id, err)
	}
	return nil
}

func (e *Engine) stopResizeStart(id string, size cloud.Size) error {
	state := func(action string) error {
		op, err := e.client.UpdateInstanceState(id, api.InstanceStatePut{Action: action, Timeout: 60}, "")
		if err == nil {
			err = op.Wait()
		}
		return err
	}
	if err := state("stop"); err != nil {
		return fmt.Errorf("Stopping to resize failed, so the machine kept its size: %w", err)
	}
	if err := e.applySize(id, size); err != nil {
		return fmt.Errorf("Resizing failed, so the machine kept its size and is stopped. Start it when you're ready. %w", err)
	}
	e.forgetBoot(id)
	if err := state("start"); err != nil {
		return fmt.Errorf("The machine was resized but didn't start again. Start it yourself. %w", err)
	}
	return nil
}

func (e *Engine) SaveRestorePoint(ctx context.Context, id, name string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if m.RestorePointsOff != "" {
		return cloud.StateError{Message: m.RestorePointsOff}
	}
	if err := cloud.CanSaveRestorePoint(m, cloud.Quota{DiskMB: cloud.Limit{Unlimited: true}}); err != nil {
		return err
	}
	name, err = cloud.RestorePointName(name, m, time.Now())
	if err != nil {
		return err
	}
	return e.during(id, "Saving a restore point", func() error {
		op, err := e.client.CreateInstanceSnapshot(id, api.InstanceSnapshotsPost{Name: name})
		if err == nil {
			err = op.Wait()
		}
		if err != nil {
			return fmt.Errorf("saving a restore point of %s: %w", id, err)
		}
		return nil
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
	inst, etag, err := e.client.GetInstance(id)
	if err != nil {
		return err
	}
	put := inst.Writable()
	put.Restore = restorePointID
	if e.client.HasExtension(diskOnlyRestore) {
		put.DiskOnly = true
	} else {
		snap, _, err := e.client.GetInstanceSnapshot(id, restorePointID)
		if err != nil {
			return fmt.Errorf("reading restore point %s: %w", restorePointID, err)
		}
		if !sameDevices(snap.Devices, inst.Devices) {
			return cloud.StateError{Message: "Disks were added or removed since this restore point. This Incus server can only restore the whole machine, which would undo that, so Lodger won't restore it."}
		}
	}
	size := sizeOf(inst.Config)
	return e.during(id, "Restoring", func() error {
		op, err := e.client.UpdateInstance(id, put, etag)
		if err == nil {
			err = op.Wait()
		}
		if err != nil {
			return fmt.Errorf("restoring %s: %w", id, err)
		}
		if put.DiskOnly {
			return nil
		}
		after, etag, err := e.client.GetInstance(id)
		if err != nil {
			return fmt.Errorf("reading %s after restoring: %w", id, err)
		}
		cfg, changed := withSize(after.Config, size)
		if !changed {
			return nil
		}
		keep := after.Writable()
		keep.Config = cfg
		op, err = e.client.UpdateInstance(id, keep, etag)
		if err == nil {
			err = op.Wait()
		}
		if err != nil {
			return fmt.Errorf("restored %s, but couldn't put its CPU and memory back: %w", id, err)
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
	return e.during(id, "Deleting a restore point", func() error {
		op, err := e.client.DeleteInstanceSnapshot(id, restorePointID)
		if err == nil {
			err = op.Wait()
		}
		if err != nil {
			return fmt.Errorf("deleting restore point %s of %s: %w", restorePointID, id, err)
		}
		return nil
	})
}

func (e *Engine) updateInstance(id string, put api.InstancePut, etag string) error {
	e.mu.Lock()
	p, had := e.pending[id]
	if !had {
		p = &pendingState{since: time.Now()}
		e.pending[id] = p
	}
	p.disking = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		p.disking = false
		if !had && !p.busy() && p.actionErr == "" && p.createErr == "" {
			delete(e.pending, id)
		}
		e.mu.Unlock()
	}()
	op, err := e.client.UpdateInstance(id, put, etag)
	if err != nil {
		return err
	}
	return op.Wait()
}
