package cloud

import (
	"context"
	"errors"
	"testing"
)

type recorder struct{ calls []string }

func (r *recorder) Info(context.Context) EngineInfo { return EngineInfo{Name: "Test"} }
func (r *recorder) Offer(context.Context) (Offer, error) {
	r.calls = append(r.calls, "offer")
	return Offer{}, nil
}
func (r *recorder) Machines(context.Context, bool) ([]Machine, error) {
	r.calls = append(r.calls, "machines")
	return nil, nil
}
func (r *recorder) Machine(context.Context, string) (Machine, error) {
	r.calls = append(r.calls, "machine")
	return Machine{}, nil
}
func (r *recorder) Create(context.Context, Spec) (Machine, error) {
	r.calls = append(r.calls, "create")
	return Machine{}, nil
}
func (r *recorder) Delete(context.Context, string) error {
	r.calls = append(r.calls, "delete")
	return nil
}
func (r *recorder) Stop(context.Context, string) error {
	r.calls = append(r.calls, "stop")
	return nil
}
func (r *recorder) Start(context.Context, string) error {
	r.calls = append(r.calls, "start")
	return nil
}
func (r *recorder) AddDisk(context.Context, string, int) error {
	r.calls = append(r.calls, "adddisk")
	return nil
}
func (r *recorder) RemoveDisk(context.Context, string, string) error {
	r.calls = append(r.calls, "removedisk")
	return nil
}

func (r *recorder) SaveRestorePoint(context.Context, string, string) error {
	r.calls = append(r.calls, "save")
	return nil
}
func (r *recorder) Restore(context.Context, string, string) error {
	r.calls = append(r.calls, "restore")
	return nil
}
func (r *recorder) DeleteRestorePoint(context.Context, string, string) error {
	r.calls = append(r.calls, "deleterp")
	return nil
}

func (r *recorder) Resize(context.Context, string, int, int) error {
	r.calls = append(r.calls, "resize")
	return nil
}

func (r *recorder) SaveImage(context.Context, string, string) error {
	r.calls = append(r.calls, "saveimage")
	return nil
}
func (r *recorder) DeleteImage(context.Context, string) error {
	r.calls = append(r.calls, "deleteimage")
	return nil
}

func (r *recorder) ImportImage(context.Context, ImportSpec) error {
	r.calls = append(r.calls, "import")
	return nil
}

func TestReadOnlyBlocksEveryWrite(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	e := ReadOnly(rec)

	if !e.Info(ctx).ReadOnly || e.Info(ctx).Name != "Test" {
		t.Fatalf("info = %+v, want the engine's info marked read-only", e.Info(ctx))
	}
	_, err1 := e.Create(ctx, Spec{})
	errs := []error{
		err1,
		e.Delete(ctx, "1"),
		e.Stop(ctx, "1"),
		e.Start(ctx, "1"),
		e.AddDisk(ctx, "1", 10),
		e.RemoveDisk(ctx, "1", "2"),
		e.SaveRestorePoint(ctx, "1", "x"),
		e.Restore(ctx, "1", "2"),
		e.DeleteRestorePoint(ctx, "1", "2"),
		e.Resize(ctx, "1", 2, 2048),
		e.SaveImage(ctx, "1", "x"),
		e.DeleteImage(ctx, "1"),
		e.ImportImage(ctx, ImportSpec{}),
	}
	for i, err := range errs {
		var serr StateError
		if !errors.As(err, &serr) {
			t.Errorf("write %d: err = %v, want a StateError", i, err)
		}
	}
	e.Offer(ctx)
	e.Machines(ctx, true)
	e.Machine(ctx, "1")
	want := []string{"offer", "machines", "machine"}
	if len(rec.calls) != len(want) {
		t.Fatalf("engine calls = %v, want only %v", rec.calls, want)
	}
	for i := range want {
		if rec.calls[i] != want[i] {
			t.Fatalf("engine calls = %v, want only %v", rec.calls, want)
		}
	}
}
