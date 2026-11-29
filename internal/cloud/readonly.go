package cloud

import "context"

const readOnlyMessage = "Lodger is running read-only, so it doesn't change anything. Start it without -read-only to make changes."

type readOnly struct{ engine Engine }

func ReadOnly(e Engine) Engine { return readOnly{e} }

func (r readOnly) Info(ctx context.Context) EngineInfo {
	info := r.engine.Info(ctx)
	info.ReadOnly = true
	return info
}

func (r readOnly) Offer(ctx context.Context) (Offer, error) { return r.engine.Offer(ctx) }

func (r readOnly) Machines(ctx context.Context, group bool) ([]Machine, error) {
	return r.engine.Machines(ctx, group)
}

func (r readOnly) Machine(ctx context.Context, id string) (Machine, error) {
	return r.engine.Machine(ctx, id)
}

func (readOnly) Create(context.Context, Spec) (Machine, error) {
	return Machine{}, StateError{readOnlyMessage}
}

func (readOnly) Delete(context.Context, string) error { return StateError{readOnlyMessage} }

func (readOnly) Stop(context.Context, string) error { return StateError{readOnlyMessage} }

func (readOnly) Start(context.Context, string) error { return StateError{readOnlyMessage} }

func (readOnly) AddDisk(context.Context, string, int) error { return StateError{readOnlyMessage} }

func (readOnly) RemoveDisk(context.Context, string, string) error { return StateError{readOnlyMessage} }

func (readOnly) SaveRestorePoint(context.Context, string, string) error {
	return StateError{readOnlyMessage}
}

func (readOnly) Resize(context.Context, string, int, int) error { return StateError{readOnlyMessage} }

func (readOnly) SaveImage(context.Context, string, string) error { return StateError{readOnlyMessage} }

func (readOnly) ImportImage(context.Context, ImportSpec) error { return StateError{readOnlyMessage} }

func (readOnly) DeleteImage(context.Context, string) error { return StateError{readOnlyMessage} }

func (readOnly) Restore(context.Context, string, string) error { return StateError{readOnlyMessage} }

func (readOnly) DeleteRestorePoint(context.Context, string, string) error {
	return StateError{readOnlyMessage}
}
