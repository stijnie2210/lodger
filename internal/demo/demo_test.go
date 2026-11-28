package demo

import (
	"context"
	"errors"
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
	if m.Status != cloud.StatusStopping {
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
