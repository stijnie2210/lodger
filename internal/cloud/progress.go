package cloud

import "time"

type Stage struct {
	Label string     `json:"label"`
	At    *time.Time `json:"at,omitempty"`
}

type Progress struct {
	Stages  []Stage `json:"stages"`
	Current int     `json:"current"`
	Failed  bool    `json:"failed"`
}

const (
	StageQueued = iota
	StagePreparing
	StageBooting
	StageRunning
)

var stageLabels = [...]string{"Queued", "Preparing disk", "Booting", "Running"}

func NewProgress(current int, failed bool, stamps [len(stageLabels)]*time.Time) Progress {
	p := Progress{Current: current, Failed: failed, Stages: make([]Stage, len(stageLabels))}
	for i, l := range stageLabels {
		p.Stages[i] = Stage{Label: l}
		if i <= current {
			p.Stages[i].At = stamps[i]
		}
	}
	return p
}

func Stamp(t time.Time) *time.Time {
	if t.IsZero() || t.Unix() <= 0 {
		return nil
	}
	u := t.UTC()
	return &u
}
