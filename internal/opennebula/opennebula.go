package opennebula

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/image"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/OpenNebula/one/src/oca/go/src/goca"
	"github.com/OpenNebula/one/src/oca/go/src/goca/parameters"
	"github.com/OpenNebula/one/src/oca/go/src/goca/schemas/shared"
	tmpl "github.com/OpenNebula/one/src/oca/go/src/goca/schemas/template"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type Config struct {
	Endpoint string
	AuthFile string
	Home     string
}

type Engine struct {
	ctrl *goca.Controller
	home string
	user string

	groupOnce sync.Once
	group     string

	mu      sync.Mutex
	resumed map[int]time.Time
	gates   map[string]gateCheck
	jobs    map[int]job
	http    *http.Client
	netLock map[string]*sync.Mutex
}

func ConfigFromEnv() Config {
	home, _ := os.UserHomeDir()
	cfg := Config{AuthFile: os.Getenv("ONE_AUTH"), Home: home}
	if cfg.AuthFile == "" {
		cfg.AuthFile = filepath.Join(home, ".one", "one_auth")
	}
	return cfg
}

var ErrNoEndpoint = errors.New("no OpenNebula endpoint given")

func New(cfg Config) (*Engine, error) {
	if cfg.Endpoint == "" {
		return nil, ErrNoEndpoint
	}
	user, pass, err := readAuth(cfg.AuthFile)
	if err != nil {
		return nil, err
	}
	client, err := goca.NewClientFromConfig(goca.OneConfig{Token: user + ":" + pass, Endpoint: cfg.Endpoint})
	if err != nil {
		return nil, err
	}
	return &Engine{ctrl: goca.NewController(client), home: cfg.Home, user: user, resumed: map[int]time.Time{}, netLock: map[string]*sync.Mutex{}, gates: map[string]gateCheck{}, jobs: map[int]job{}, http: gateClient()}, nil
}

func (e *Engine) Warnings(cfg Config) []string {
	var out []string
	if u, err := url.Parse(cfg.Endpoint); err == nil && u.Scheme == "http" {
		if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			out = append(out, "the endpoint uses http, so your OpenNebula password travels unencrypted with every request; use https if your provider offers it")
		}
	}
	if info, err := os.Stat(cfg.AuthFile); err == nil && info.Mode().Perm()&0o077 != 0 {
		out = append(out, fmt.Sprintf("%s can be read by other users on this computer; run chmod 600 on it", cfg.AuthFile))
	}
	return out
}

func readAuth(path string) (string, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", fmt.Errorf("reading OpenNebula credentials: %w (put user:password in %s or point ONE_AUTH at a file)", err, path)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Scan()
	user, pass, ok := strings.Cut(strings.TrimSpace(s.Text()), ":")
	if !ok || user == "" || pass == "" {
		return "", "", fmt.Errorf("%s should contain one line: user:password", path)
	}
	return user, pass, nil
}

func (e *Engine) Info(ctx context.Context) cloud.EngineInfo {
	e.groupOnce.Do(func() {
		if me, err := e.ctrl.User(-1).InfoContext(ctx, false); err == nil {
			e.group = me.GName
		}
	})
	return cloud.EngineInfo{Name: "OpenNebula", ScopeKind: "group", Scope: e.group, Owners: true, Import: cloud.ImportFromURL}
}

type snapshot struct {
	offer cloud.Offer
	plans map[string]netPlan
}

func (e *Engine) snapshot(ctx context.Context) (snapshot, error) {
	tpls, err := e.ctrl.Templates().InfoContext(ctx, parameters.PoolWhoAll)
	if err != nil {
		return snapshot{}, fmt.Errorf("listing templates: %w", err)
	}
	vnets, err := e.ctrl.VirtualNetworks().InfoContext(ctx, parameters.PoolWhoAll)
	if err != nil {
		return snapshot{}, fmt.Errorf("listing networks: %w", err)
	}
	me, err := e.ctrl.User(-1).InfoContext(ctx, false)
	if err != nil {
		return snapshot{}, fmt.Errorf("reading your user: %w", err)
	}
	var groupQuota, groupDefaults shared.QuotasList
	if g, err := e.ctrl.Group(me.GID).InfoContext(ctx, false); err == nil {
		groupQuota, groupDefaults = g.QuotasList, g.DefaultGroupQuotas
	}

	s := snapshot{plans: map[string]netPlan{}}
	s.offer.Images = images(tpls, e.diskImages(ctx, tpls), e.user)
	for _, v := range vnets.VirtualNetworks {
		if len(v.ARs) == 0 {
			if full, err := e.ctrl.VirtualNetwork(v.ID).InfoContext(ctx, false); err == nil {
				v = *full
			}
		}
		p := plan(v)
		s.plans[p.network.ID] = p
		s.offer.Networks = append(s.offer.Networks, p.network)
	}
	profileKeys, _ := me.Template.GetStr("SSH_PUBLIC_KEY")
	s.offer.Keys = cloud.MergeKeys(
		cloud.ParseAuthorizedKeys(profileKeys, "OpenNebula profile"),
		cloud.LocalKeys(e.home),
	)
	s.offer.Quota = combineQuota(me.QuotasList, me.DefaultUserQuotas, groupQuota, groupDefaults)
	s.offer.Sizes = cloud.Sizes(s.offer.Quota)
	return s, nil
}

func (e *Engine) diskImages(ctx context.Context, tpls *tmpl.Pool) map[int]diskImage {
	out := map[int]diskImage{}
	for i := range tpls.Templates {
		id, ok := firstDiskImage(&tpls.Templates[i].Template)
		if !ok {
			continue
		}
		if _, done := out[id]; done {
			continue
		}
		img, err := e.ctrl.Image(id).InfoContext(ctx, false)
		if err != nil {
			continue
		}
		state := ""
		if st, err := img.State(); err == nil {
			state = st.String()
		}
		ds := -1
		if img.DatastoreID != nil {
			ds = *img.DatastoreID
		}
		out[id] = diskImage{sizeMB: img.Size, persistent: img.Persistent != nil && *img.Persistent == 1, state: state, datastore: ds}
	}
	return out
}

func (e *Engine) Offer(ctx context.Context) (cloud.Offer, error) {
	s, err := e.snapshot(ctx)
	return s.offer, err
}

func (e *Engine) imageNames(ctx context.Context) map[string]string {
	names := map[string]string{}
	tpls, err := e.ctrl.Templates().InfoContext(ctx, parameters.PoolWhoAll)
	if err != nil {
		return names
	}
	for _, t := range tpls.Templates {
		names[strconv.Itoa(t.ID)] = t.Name
	}
	return names
}

func (e *Engine) Machines(ctx context.Context, group bool) ([]cloud.Machine, error) {
	who := parameters.PoolWhoMine
	if group {
		who = parameters.PoolWhoGroup
	}
	pool, err := e.ctrl.VMs().InfoExtendedContext(ctx, who)
	if err != nil {
		return nil, fmt.Errorf("listing machines: %w", err)
	}
	names := e.imageNames(ctx)
	out := make([]cloud.Machine, 0, len(pool.VMs))
	for i := range pool.VMs {
		m := machineWith(&pool.VMs[i], names, e.user, time.Now(), e.resumedAt(pool.VMs[i].ID), e.oneGateDown)
		e.withJob(pool.VMs[i].ID, &m)
		out = append(out, m)
	}
	return out, nil
}

func (e *Engine) Machine(ctx context.Context, id string) (cloud.Machine, error) {
	n, err := parseID(id)
	if err != nil {
		return cloud.Machine{}, err
	}
	v, err := e.ctrl.VM(n).InfoContext(ctx, false)
	if err != nil {
		if isNotFound(err) {
			return cloud.Machine{}, fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
		}
		return cloud.Machine{}, err
	}
	m := machineWith(v, e.imageNames(ctx), e.user, time.Now(), e.resumedAt(n), e.oneGateDown)
	e.withJob(n, &m)
	return m, nil
}

func (e *Engine) Create(ctx context.Context, spec cloud.Spec) (cloud.Machine, error) {
	s, err := e.snapshot(ctx)
	if err != nil {
		return cloud.Machine{}, err
	}
	if err := cloud.Validate(spec, s.offer); err != nil {
		return cloud.Machine{}, err
	}
	tplID, _ := strconv.Atoi(spec.ImageID)
	base, err := e.ctrl.Template(tplID).InfoContext(ctx, false, false)
	if err != nil {
		return cloud.Machine{}, fmt.Errorf("reading template %s: %w", spec.ImageID, err)
	}
	var img cloud.Image
	for _, i := range s.offer.Images {
		if i.ID == spec.ImageID {
			img = i
		}
	}
	size, err := cloud.ResolveSize(spec, img)
	if err != nil {
		return cloud.Machine{}, err
	}
	key, _ := cloud.KeyByID(s.offer, spec.KeyID)
	ar := s.plans[spec.NetworkID].arID
	if ar == "" {
		extra := extraTemplate(&base.Template, size, spec.NetworkID, "", key.Public)
		id, err := e.ctrl.Template(tplID).InstantiateContext(ctx, spec.Name, false, extra, false)
		if err != nil {
			return cloud.Machine{}, fmt.Errorf("creating machine: %w", err)
		}
		return e.Machine(ctx, strconv.Itoa(id))
	}

	lock := e.networkLock(spec.NetworkID)
	lock.Lock()
	defer lock.Unlock()
	netID, _ := strconv.Atoi(spec.NetworkID)
	skip := map[string]bool{}
	for attempt := 0; ; attempt++ {
		full, err := e.ctrl.VirtualNetwork(netID).InfoContext(ctx, false)
		if err != nil {
			return cloud.Machine{}, fmt.Errorf("reading network %s: %w", spec.NetworkID, err)
		}
		ip, err := freeIP(*full, ar, skip)
		if err != nil {
			return cloud.Machine{}, err
		}
		extra := extraTemplate(&base.Template, size, spec.NetworkID, ip, key.Public)
		id, err := e.ctrl.Template(tplID).InstantiateContext(ctx, spec.Name, false, extra, false)
		if err == nil {
			return e.Machine(ctx, strconv.Itoa(id))
		}
		if !leaseTaken(err) || attempt == 2 {
			return cloud.Machine{}, fmt.Errorf("creating machine: %w", err)
		}
		slog.Info("address was taken in the meantime, trying the next one", "ip", ip)
		skip[ip] = true
	}
}

func (e *Engine) networkLock(id string) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	if l, ok := e.netLock[id]; ok {
		return l
	}
	l := &sync.Mutex{}
	e.netLock[id] = l
	return l
}

func (e *Engine) Stop(ctx context.Context, id string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if err := cloud.NotBusy(m); err != nil {
		return err
	}
	if err := cloud.CanStop(m.Status); err != nil {
		return err
	}
	n, _ := parseID(id)
	if err := e.ctrl.VM(n).PoweroffContext(ctx); err != nil {
		return fmt.Errorf("stopping machine %s: %w", id, err)
	}
	return nil
}

func (e *Engine) Start(ctx context.Context, id string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	if err := cloud.NotBusy(m); err != nil {
		return err
	}
	if err := cloud.CanStart(m.Status); err != nil {
		return err
	}
	n, _ := parseID(id)
	ctl := e.ctrl.VM(n)
	if v, err := ctl.InfoContext(ctx, false); err == nil && reportsReady(v) {
		if err := ctl.UpdateContext(ctx, `READY="NO"`, parameters.Merge); err != nil {
			slog.Warn("could not reset READY before starting", "id", id, "err", err)
		}
	}
	if err := ctl.ResumeContext(ctx); err != nil {
		return fmt.Errorf("starting machine %s: %w", id, err)
	}
	e.mu.Lock()
	e.resumed[n] = time.Now()
	e.mu.Unlock()
	return nil
}

const gateRecheck = time.Minute

type gateCheck struct {
	at   time.Time
	down bool
}

const maxGates = 16

func gateClient() *http.Client {
	return &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func gateURL(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

func (e *Engine) oneGateDown(endpoint string) bool {
	if !gateURL(endpoint) {
		return false
	}
	e.mu.Lock()
	c, ok := e.gates[endpoint]
	full := !ok && len(e.gates) >= maxGates
	e.mu.Unlock()
	if ok && time.Since(c.at) < gateRecheck {
		return c.down
	}
	if full {
		return false
	}
	down := false
	if resp, err := e.http.Get(endpoint); err == nil {
		resp.Body.Close()
		down = resp.StatusCode >= 500
	}
	if down {
		slog.Warn("OneGate answers with an error, so Lodger doesn't wait for machines to report READY", "endpoint", endpoint)
	}
	e.mu.Lock()
	e.gates[endpoint] = gateCheck{at: time.Now(), down: down}
	e.mu.Unlock()
	return down
}

type job struct {
	task    string
	problem string
	at      time.Time
}

const (
	jobProblemShown = 15 * time.Minute
	resizeStopLimit = 5 * time.Minute
)

func (e *Engine) withJob(id int, m *cloud.Machine) {
	e.mu.Lock()
	j, ok := e.jobs[id]
	e.mu.Unlock()
	if !ok {
		return
	}
	if j.task != "" {
		m.Busy = j.task
	}
	if j.problem != "" && time.Since(j.at) < jobProblemShown && m.Status != cloud.StatusDeleted {
		m.Problem = j.problem
	}
}

func (e *Engine) setJob(id int, task, problem string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if task == "" && problem == "" {
		delete(e.jobs, id)
		return
	}
	e.jobs[id] = job{task: task, problem: problem, at: time.Now()}
}

func resizeTemplate(size cloud.Size) string {
	return fmt.Sprintf("CPU=%d\nVCPU=%d\nMEMORY=%d", size.CPU, size.CPU, size.MemoryMB)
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
	n, _ := parseID(id)
	ctl := e.ctrl.VM(n)
	if m.Status == cloud.StatusStopped {
		e.setJob(n, "", "")
		if err := ctl.ResizeContext(ctx, resizeTemplate(size), true); err != nil {
			return fmt.Errorf("resizing machine %s: %w", id, err)
		}
		return nil
	}
	if err := ctl.PoweroffContext(ctx); err != nil {
		return fmt.Errorf("stopping machine %s to resize it: %w", id, err)
	}
	e.setJob(n, "Resizing", "")
	go e.finishResize(n, size)
	return nil
}

func (e *Engine) finishResize(n int, size cloud.Size) {
	ctx, cancel := context.WithTimeout(context.Background(), resizeStopLimit+2*time.Minute)
	defer cancel()
	ctl := e.ctrl.VM(n)
	deadline := time.Now().Add(resizeStopLimit)
	for {
		v, err := ctl.InfoContext(ctx, false)
		if err == nil {
			if state, _, _ := v.StateString(); state == "POWEROFF" {
				break
			}
		}
		if time.Now().After(deadline) {
			e.setJob(n, "", "The machine didn't stop within five minutes, so Lodger didn't resize it.")
			return
		}
		time.Sleep(3 * time.Second)
	}
	if err := ctl.ResizeContext(ctx, resizeTemplate(size), true); err != nil {
		slog.Error("resize failed", "id", n, "err", err)
		e.setJob(n, "", "Resizing failed, so the machine kept its size and is stopped. Start it when you're ready. "+err.Error())
		return
	}
	if v, err := ctl.InfoContext(ctx, false); err == nil && reportsReady(v) {
		if err := ctl.UpdateContext(ctx, `READY="NO"`, parameters.Merge); err != nil {
			slog.Warn("could not reset READY before starting", "id", n, "err", err)
		}
	}
	if err := ctl.ResumeContext(ctx); err != nil {
		slog.Error("start after resize failed", "id", n, "err", err)
		e.setJob(n, "", "The machine was resized but didn't start again. Start it yourself. "+err.Error())
		return
	}
	e.mu.Lock()
	e.resumed[n] = time.Now()
	e.mu.Unlock()
	e.setJob(n, "", "")
}

func (e *Engine) resumedAt(id int) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resumed[id]
}

const deleteWatch = 15 * time.Minute

func (e *Engine) Delete(ctx context.Context, id string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	n, _ := parseID(id)
	if err := e.ctrl.VM(n).TerminateContext(ctx); err != nil {
		if isNotFound(err) {
			return fmt.Errorf("%w: machine %s", cloud.ErrNotFound, id)
		}
		return fmt.Errorf("deleting machine %s: %w", id, err)
	}
	e.setJob(n, "", "")
	if m.Status == cloud.StatusRunning {
		go e.watchDelete(n, m.Name, cloud.KeptDisks(m))
	}
	return nil
}

func (e *Engine) watchDelete(n int, name string, kept []string) {
	ctx, cancel := context.WithTimeout(context.Background(), deleteWatch)
	defer cancel()
	ctl := e.ctrl.VM(n)
	forced := false
	for ctx.Err() == nil {
		time.Sleep(5 * time.Second)
		v, err := ctl.InfoContext(ctx, false)
		if err != nil {
			if isNotFound(err) {
				e.setJob(n, "", "")
				return
			}
			continue
		}
		state, lcm, _ := v.StateString()
		if state == "DONE" {
			e.setJob(n, "", "")
			return
		}
		if forced || state != "ACTIVE" || lcm != "RUNNING" {
			continue
		}
		if len(kept) > 0 {
			e.setJob(n, "", cloud.NotDeleted(name, kept).Message)
			return
		}
		slog.Warn("machine didn't shut down, forcing it off to delete it", "id", n)
		e.setJob(n, cloud.ForcingOff, "")
		if err := ctl.TerminateHardContext(ctx); err != nil {
			e.setJob(n, "", "Deleting failed: the machine didn't shut down and forcing it off failed too. "+err.Error())
			return
		}
		forced = true
	}
}

func isNotFound(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "not found")
}

func (e *Engine) Version(ctx context.Context) (string, error) {
	return e.ctrl.SystemVersionContext(ctx)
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
	n, _ := parseID(id)
	if err := e.ctrl.VM(n).DiskAttachContext(ctx, volatileDisk(sizeGB)); err != nil {
		return fmt.Errorf("adding a disk to machine %s: %w", id, err)
	}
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
	tid, err := strconv.Atoi(m.ImageID)
	if err != nil {
		return cloud.StateError{Message: "Lodger doesn't know which template this machine was made from, so it can't save it."}
	}
	orig, err := e.ctrl.Template(tid).InfoContext(ctx, false, false)
	if err != nil {
		return cloud.StateError{Message: "The template this machine was made from is gone, so Lodger can't save it as a new image."}
	}
	disk, err := e.rootDisk(m)
	if err != nil {
		return err
	}
	n, _ := parseID(id)
	imageID, err := e.ctrl.VM(n).Disk(disk).SaveasContext(ctx, name, "", -1)
	if err != nil {
		return fmt.Errorf("saving the disk of machine %s: %w", id, err)
	}
	if _, err := e.ctrl.Templates().CreateContext(ctx, savedTemplate(&orig.Template, name, m.Name, imageID, m.CPU, m.MemoryMB)); err != nil {
		go e.dropImage(imageID)
		return fmt.Errorf("making a template for the saved image: %w", err)
	}
	go e.settleImage(imageID)
	return nil
}

func (e *Engine) waitForImage(ctx context.Context, imageID int) (*image.Image, error) {
	for ctx.Err() == nil {
		img, err := e.ctrl.Image(imageID).InfoContext(ctx, false)
		if err != nil {
			return nil, err
		}
		if st, err := img.State(); err == nil && st != image.Locked && st != image.Init {
			return img, nil
		}
		time.Sleep(5 * time.Second)
	}
	return nil, ctx.Err()
}

func (e *Engine) settleImage(imageID int) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	img, err := e.waitForImage(ctx, imageID)
	if err != nil {
		slog.Warn("couldn't follow the saved image", "image", imageID, "err", err)
		return
	}
	if img.Persistent != nil && *img.Persistent == 1 {
		if err := e.ctrl.Image(imageID).PersistentContext(ctx, false); err != nil {
			slog.Warn("couldn't make the saved image non-persistent", "image", imageID, "err", err)
		}
	}
}

func (e *Engine) dropImage(imageID int) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if _, err := e.waitForImage(ctx, imageID); err == nil {
		if err := e.ctrl.Image(imageID).DeleteContext(ctx); err != nil {
			slog.Warn("couldn't delete the saved disk after a failed save", "image", imageID, "err", err)
		}
	}
}

func (e *Engine) imageDatastore(ctx context.Context) int {
	tpls, err := e.ctrl.Templates().InfoContext(ctx, parameters.PoolWhoAll)
	if err != nil {
		return 1
	}
	count := map[int]int{}
	for _, d := range e.diskImages(ctx, tpls) {
		if d.datastore >= 0 {
			count[d.datastore]++
		}
	}
	best, most := 1, 0
	for ds, n := range count {
		if n > most || n == most && ds < best {
			best, most = ds, n
		}
	}
	return best
}

func (e *Engine) ImportImage(ctx context.Context, spec cloud.ImportSpec) error {
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if err := cloud.ValidateImport(spec, cloud.ImportFromURL, offer); err != nil {
		return err
	}
	ds := e.imageDatastore(ctx)
	imageID, err := e.ctrl.Images().CreateContext(ctx, importImageTemplate(spec.Name, spec.URL), uint(ds))
	if err != nil {
		return fmt.Errorf("importing the image: %w", err)
	}
	if _, err := e.ctrl.Templates().CreateContext(ctx, importedTemplate(spec.Name, spec.URL, spec.User, imageID)); err != nil {
		go e.dropImage(imageID)
		return fmt.Errorf("making a template for the imported image: %w", err)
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
	tid, _ := strconv.Atoi(imageID)
	t, err := e.ctrl.Template(tid).InfoContext(ctx, false, false)
	if err != nil {
		return fmt.Errorf("%w: %s", cloud.ErrImageNotFound, imageID)
	}
	diskID, hasDisk := firstDiskImage(&t.Template)
	if hasDisk {
		img, err := e.ctrl.Image(diskID).InfoContext(ctx, false)
		if err == nil && img.RunningVMs > 0 {
			return cloud.StateError{Message: fmt.Sprintf("%d machine(s) made from this image still use its disk. Delete them first.", img.RunningVMs)}
		}
		if err != nil || img.UName != e.user {
			hasDisk = false
		}
	}
	if err := e.ctrl.Template(tid).DeleteContext(ctx); err != nil {
		return fmt.Errorf("deleting image %s: %w", imageID, err)
	}
	if hasDisk {
		if err := e.ctrl.Image(diskID).DeleteContext(ctx); err != nil {
			return fmt.Errorf("the image is gone, but its disk couldn't be deleted: %w", err)
		}
	}
	return nil
}

func (e *Engine) rootDisk(m cloud.Machine) (int, error) {
	if len(m.Disks) == 0 || !m.Disks[0].Root {
		return 0, cloud.StateError{Message: "This machine has no root disk Lodger can save."}
	}
	return strconv.Atoi(m.Disks[0].ID)
}

func (e *Engine) SaveRestorePoint(ctx context.Context, id, name string) error {
	m, err := e.Machine(ctx, id)
	if err != nil {
		return err
	}
	offer, err := e.Offer(ctx)
	if err != nil {
		return err
	}
	if err := cloud.CanSaveRestorePoint(m, offer.Quota); err != nil {
		return err
	}
	name, err = cloud.RestorePointName(name, m, time.Now())
	if err != nil {
		return err
	}
	disk, err := e.rootDisk(m)
	if err != nil {
		return err
	}
	n, _ := parseID(id)
	if _, err := e.ctrl.VM(n).Disk(disk).SnapshotCreateContext(ctx, name); err != nil {
		return fmt.Errorf("saving a restore point of machine %s: %w", id, err)
	}
	return nil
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
	disk, err := e.rootDisk(m)
	if err != nil {
		return err
	}
	snap, _ := strconv.Atoi(restorePointID)
	n, _ := parseID(id)
	if err := e.ctrl.VM(n).Disk(disk).SnapshotRevertContext(ctx, snap); err != nil {
		return fmt.Errorf("restoring machine %s: %w", id, err)
	}
	return nil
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
	disk, err := e.rootDisk(m)
	if err != nil {
		return err
	}
	snap, _ := strconv.Atoi(restorePointID)
	n, _ := parseID(id)
	if err := e.ctrl.VM(n).Disk(disk).SnapshotDeleteContext(ctx, snap); err != nil {
		return fmt.Errorf("deleting restore point %s of machine %s: %w", restorePointID, id, err)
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
	for _, d := range m.Disks {
		if d.ID != diskID {
			continue
		}
		if !d.Removable {
			return cloud.StateError{Message: "Only extra data disks can be removed, not the root disk or an image."}
		}
		n, _ := parseID(id)
		disk, _ := strconv.Atoi(diskID)
		if err := e.ctrl.VM(n).Disk(disk).DetachContext(ctx); err != nil {
			return fmt.Errorf("removing disk %s from machine %s: %w", diskID, id, err)
		}
		return nil
	}
	return fmt.Errorf("%w: %s", cloud.ErrDiskNotFound, diskID)
}
