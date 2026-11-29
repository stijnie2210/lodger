package demo

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stijnie2210/lodger/internal/cloud"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestLifecycle(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)

	offer, _ := e.Offer(ctx)
	spec := cloud.Spec{Name: "api-1", ImageID: "2", SizeID: "s", NetworkID: "12", KeyID: offer.Keys[0].ID}
	m, err := e.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != cloud.StatusQueued || m.Access.Ready {
		t.Errorf("new machine: %+v", m)
	}

	if m.Progress.Current != cloud.StageQueued || m.Progress.Stages[0].At == nil || m.Progress.Stages[1].At != nil {
		t.Errorf("new machine progress: %+v", m.Progress)
	}

	c.advance(6 * time.Second)
	m, _ = e.Machine(ctx, m.ID)
	if m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting {
		t.Errorf("booting machine: %s %+v", m.Status, m.Progress)
	}

	c.advance(4 * time.Second)
	m, _ = e.Machine(ctx, m.ID)
	if m.Status != cloud.StatusRunning || !m.Access.Ready || m.Access.Command != "ssh debian@"+m.Addresses[0].IP || m.Access.Reach != cloud.ReachPrivate {
		t.Errorf("running machine: %+v", m)
	}

	if err := e.Delete(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	m, _ = e.Machine(ctx, m.ID)
	if m.Status != cloud.StatusDeleting {
		t.Errorf("deleting machine: %+v", m)
	}
	c.advance(5 * time.Second)
	if _, err := e.Machine(ctx, m.ID); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("deleted machine should be gone, got %v", err)
	}
}

func TestRejectsMacOnlyNetworkAndQuota(t *testing.T) {
	ctx := context.Background()
	e := New(t.TempDir(), nil)
	offer, _ := e.Offer(ctx)
	key := offer.Keys[0].ID

	var verr cloud.ValidationError
	_, err := e.Create(ctx, cloud.Spec{Name: "x", ImageID: "1", SizeID: "s", NetworkID: "17", KeyID: key})
	if !errors.As(err, &verr) || verr.Field != "networkId" {
		t.Errorf("MAC-only network: %v", err)
	}

	for _, s := range []cloud.Spec{
		{Name: "big", ImageID: "1", SizeID: "m", NetworkID: "14", KeyID: key},
	} {
		if _, err := e.Create(ctx, s); err != nil {
			t.Fatalf("%s: %v", s.Name, err)
		}
	}
	_, err = e.Create(ctx, cloud.Spec{Name: "one-too-many", ImageID: "1", SizeID: "xl", NetworkID: "14", KeyID: key})
	if !errors.As(err, &verr) || verr.Field != "sizeId" {
		t.Errorf("over quota: %v", err)
	}
}

func TestSeededFailure(t *testing.T) {
	e := New(t.TempDir(), nil)
	ms, _ := e.Machines(context.Background(), false)
	var failed *cloud.Machine
	for i := range ms {
		if ms[i].Name == "ci-runner" {
			failed = &ms[i]
		}
	}
	if failed == nil || failed.Status != cloud.StatusFailed || !failed.Progress.Failed || failed.Progress.Current != cloud.StageBooting {
		t.Fatalf("%+v", failed)
	}
}

func TestScope(t *testing.T) {
	e := New(t.TempDir(), nil)
	mine, _ := e.Machines(context.Background(), false)
	all, _ := e.Machines(context.Background(), true)
	if len(mine) != 2 || len(all) != 3 {
		t.Fatalf("mine=%d all=%d", len(mine), len(all))
	}
	for _, m := range mine {
		if !m.Mine || m.Owner != "you" {
			t.Errorf("%+v", m)
		}
	}
}

func TestRejectsUnusableImage(t *testing.T) {
	e := New(t.TempDir(), nil)
	offer, _ := e.Offer(context.Background())
	_, err := e.Create(context.Background(), cloud.Spec{Name: "x", ImageID: "4", SizeID: "s", NetworkID: "14", KeyID: offer.Keys[0].ID})
	var verr cloud.ValidationError
	if !errors.As(err, &verr) || verr.Field != "imageId" {
		t.Errorf("image without cloud-init: %v", err)
	}
}

func TestStopAndStart(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)
	ms, _ := e.Machines(ctx, false)
	var id string
	for _, m := range ms {
		if m.Name == "web-1" {
			id = m.ID
		}
	}

	var serr cloud.StateError
	if err := e.Start(ctx, id); !errors.As(err, &serr) {
		t.Fatalf("starting a running machine must be refused: %v", err)
	}
	if err := e.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if m, _ := e.Machine(ctx, id); m.Status != cloud.StatusStopping {
		t.Errorf("right after stop: %s", m.Status)
	}
	c.advance(4 * time.Second)
	m, _ := e.Machine(ctx, id)
	if m.Status != cloud.StatusStopped || m.Access.Ready || !strings.Contains(m.Access.Hint, "stopped") {
		t.Errorf("stopped: %s %+v", m.Status, m.Access)
	}
	if err := e.Stop(ctx, id); !errors.As(err, &serr) {
		t.Errorf("stopping a stopped machine must be refused: %v", err)
	}
	if err := e.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if m, _ := e.Machine(ctx, id); m.Status != cloud.StatusStarting || m.Progress.Current != cloud.StageBooting {
		t.Errorf("starting: %s %d", m.Status, m.Progress.Current)
	}
	c.advance(5 * time.Second)
	if m, _ := e.Machine(ctx, id); m.Status != cloud.StatusRunning || !m.Access.Ready {
		t.Errorf("running again: %s", m.Status)
	}
}

func TestCustomSize(t *testing.T) {
	ctx := context.Background()
	e := New(t.TempDir(), nil)
	offer, _ := e.Offer(ctx)
	key := offer.Keys[0].ID
	m, err := e.Create(ctx, cloud.Spec{Name: "custom-1", ImageID: "2", SizeID: cloud.CustomSizeID, CPU: 3, MemoryMB: 1536, DiskGB: 25, NetworkID: "14", KeyID: key})
	if err != nil {
		t.Fatal(err)
	}
	if m.CPU != 3 || m.MemoryMB != 1536 || m.DiskMB != 25600 {
		t.Errorf("%+v", m)
	}
	var verr cloud.ValidationError
	if _, err := e.Create(ctx, cloud.Spec{Name: "custom-2", ImageID: "2", SizeID: cloud.CustomSizeID, CPU: 1, MemoryMB: 1024, DiskGB: 1, NetworkID: "14", KeyID: key}); !errors.As(err, &verr) || verr.Field != "disk" {
		t.Errorf("disk below the image: %v", err)
	}
}

func TestDisks(t *testing.T) {
	ctx := context.Background()
	e := New(t.TempDir(), nil)
	ms, _ := e.Machines(ctx, false)
	var id string
	for _, m := range ms {
		if m.Name == "web-1" {
			id = m.ID
		}
	}
	if err := e.AddDisk(ctx, id, 20); err != nil {
		t.Fatal(err)
	}
	m, _ := e.Machine(ctx, id)
	if len(m.Disks) != 2 || !m.Disks[0].Root || m.Disks[1].SizeMB != 20480 || !m.Disks[1].Removable || m.Disks[1].Device != "/dev/vdb" {
		t.Fatalf("%+v", m.Disks)
	}
	offer, _ := e.Offer(ctx)
	if want := float64(20480 + m.DiskMB); offer.Quota.DiskMB.Used != want {
		t.Errorf("disk quota used: %+v, want the new disk plus web-1's restore point (%v)", offer.Quota.DiskMB, want)
	}
	var verr cloud.ValidationError
	if err := e.AddDisk(ctx, id, 190); !errors.As(err, &verr) {
		t.Errorf("over the disk quota: %v", err)
	}
	var serr cloud.StateError
	if err := e.RemoveDisk(ctx, id, "0"); !errors.As(err, &serr) {
		t.Errorf("the root disk can't be removed: %v", err)
	}
	if err := e.RemoveDisk(ctx, id, m.Disks[1].ID); err != nil {
		t.Fatal(err)
	}
	if m, _ := e.Machine(ctx, id); len(m.Disks) != 1 {
		t.Errorf("after removing: %+v", m.Disks)
	}
}

func TestStoppedHintCountsDisks(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)
	ms, _ := e.Machines(ctx, false)
	var id string
	for _, m := range ms {
		if m.Name == "web-1" {
			id = m.ID
		}
	}
	e.AddDisk(ctx, id, 5)
	e.Stop(ctx, id)
	c.advance(4 * time.Second)
	if m, _ := e.Machine(ctx, id); !strings.Contains(m.Access.Hint, "its disks are kept") {
		t.Errorf("%q", m.Access.Hint)
	}
}

func TestRestorePoints(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)
	ms, _ := e.Machines(ctx, false)
	var id string
	for _, m := range ms {
		if m.Name == "web-1" {
			id = m.ID
		}
	}
	before, _ := e.Offer(ctx)
	if err := e.SaveRestorePoint(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	m, _ := e.Machine(ctx, id)
	if len(m.RestorePoints) != 2 || m.RestorePoints[1].Name != "2026-11-29-1200" || m.Busy == "" {
		t.Errorf("after saving: %+v busy=%q", m.RestorePoints, m.Busy)
	}
	after, _ := e.Offer(ctx)
	if after.Quota.DiskMB.Used-before.Quota.DiskMB.Used != float64(m.DiskMB) {
		t.Errorf("a restore point counts the root disk toward the quota: %v -> %v", before.Quota.DiskMB.Used, after.Quota.DiskMB.Used)
	}
	c.advance(3 * time.Second)

	var serr cloud.StateError
	if err := e.Restore(ctx, id, "0"); !errors.As(err, &serr) {
		t.Errorf("restoring a running machine must be refused: %v", err)
	}
	e.Stop(ctx, id)
	c.advance(4 * time.Second)
	if err := e.Restore(ctx, id, "9"); !errors.Is(err, cloud.ErrRestorePointNotFound) {
		t.Errorf("unknown restore point: %v", err)
	}
	if err := e.Restore(ctx, id, "0"); err != nil {
		t.Fatal(err)
	}
	if m, _ := e.Machine(ctx, id); m.Busy != "Restoring" || m.Status != cloud.StatusStopped {
		t.Errorf("while restoring: %s %q", m.Status, m.Busy)
	}
	c.advance(4 * time.Second)
	if err := e.DeleteRestorePoint(ctx, id, "0"); err != nil {
		t.Fatal(err)
	}
	if m, _ := e.Machine(ctx, id); len(m.RestorePoints) != 1 || m.RestorePoints[0].ID != "1" {
		t.Errorf("after deleting: %+v", m.RestorePoints)
	}
}

func TestResize(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)
	ms, _ := e.Machines(ctx, false)
	var id string
	for _, m := range ms {
		if m.Name == "web-1" {
			id = m.ID
		}
	}
	before, _ := e.Offer(ctx)
	var verr cloud.ValidationError
	if err := e.Resize(ctx, id, 2, 4096); !errors.As(err, &verr) {
		t.Errorf("same size: %v", err)
	}
	if err := e.Resize(ctx, id, 4, 6144); err != nil {
		t.Fatal(err)
	}
	m, _ := e.Machine(ctx, id)
	if m.CPU != 4 || m.MemoryMB != 6144 || m.Busy != "Resizing" || m.ImageID != "1" {
		t.Errorf("after resize: %d CPU %d MB busy=%q image=%q", m.CPU, m.MemoryMB, m.Busy, m.ImageID)
	}
	var serr cloud.StateError
	if err := e.Stop(ctx, id); !errors.As(err, &serr) {
		t.Errorf("stopping while resizing must be refused: %v", err)
	}
	after, _ := e.Offer(ctx)
	if after.Quota.CPU.Used-before.Quota.CPU.Used != 2 || after.Quota.MemoryMB.Used-before.Quota.MemoryMB.Used != 2048 {
		t.Errorf("quota follows the new size: %+v -> %+v", before.Quota, after.Quota)
	}
	c.advance(8 * time.Second)
	if m, _ := e.Machine(ctx, id); m.Status != cloud.StatusRunning || m.Busy != "" {
		t.Errorf("running again: %s %q", m.Status, m.Busy)
	}
}

func TestSaveImage(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 29, 17, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)
	ms, _ := e.Machines(ctx, false)
	var id string
	for _, m := range ms {
		if m.Name == "web-1" {
			id = m.ID
		}
	}
	var serr cloud.StateError
	if err := e.SaveImage(ctx, id, ""); !errors.As(err, &serr) {
		t.Errorf("a running machine must be stopped first: %v", err)
	}
	e.Stop(ctx, id)
	c.advance(4 * time.Second)
	if err := e.SaveImage(ctx, id, "web-golden"); err != nil {
		t.Fatal(err)
	}
	o, _ := e.Offer(ctx)
	saved := o.Images[len(o.Images)-1]
	if saved.Name != "web-golden" || saved.SavedFrom != "web-1" || !saved.Deletable || saved.Usable || saved.CPU != 2 {
		t.Errorf("saved image: %+v", saved)
	}
	c.advance(4 * time.Second)
	o, _ = e.Offer(ctx)
	if !o.Images[len(o.Images)-1].Usable {
		t.Error("usable once saved")
	}
	m, err := e.Create(ctx, cloud.Spec{Name: "web-2", ImageID: saved.ID, SizeID: "m", NetworkID: "12", KeyID: o.Keys[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if m.Image != "web-golden" {
		t.Errorf("made from the saved image: %q", m.Image)
	}
	if err := e.DeleteImage(ctx, saved.ID); !errors.As(err, &serr) {
		t.Errorf("an image in use can't be deleted: %v", err)
	}
	if err := e.DeleteImage(ctx, "1"); !errors.As(err, &serr) {
		t.Errorf("a provider's image can't be deleted: %v", err)
	}
	e.Delete(ctx, m.ID)
	if err := e.DeleteImage(ctx, saved.ID); err != nil {
		t.Errorf("unused now: %v", err)
	}
}

func TestImportImage(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 29, 18, 0, 0, 0, time.UTC)}
	e := New(t.TempDir(), c.now)
	if e.Info(ctx).Import != cloud.ImportFromURL {
		t.Error("the demo imports from a URL")
	}
	spec := cloud.ImportSpec{Name: "noble", URL: "https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img", User: "ubuntu"}
	if err := e.ImportImage(ctx, spec); err != nil {
		t.Fatal(err)
	}
	o, _ := e.Offer(ctx)
	img := o.Images[len(o.Images)-1]
	if img.Name != "noble" || img.ImportedFrom == "" || img.Usable || !img.Deletable || img.User != "ubuntu" {
		t.Errorf("while downloading: %+v", img)
	}
	c.advance(9 * time.Second)
	o, _ = e.Offer(ctx)
	if !o.Images[len(o.Images)-1].Usable {
		t.Error("usable once downloaded")
	}
	if err := e.DeleteImage(ctx, img.ID); err != nil {
		t.Errorf("imported images can be deleted: %v", err)
	}
}
