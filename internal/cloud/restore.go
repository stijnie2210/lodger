package cloud

import (
	"fmt"
	"regexp"
	"time"
)

type RestorePoint struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

const maxRestoreName = 40

var restoreNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func RestorePointName(name string, m Machine, now time.Time) (string, error) {
	taken := map[string]bool{}
	for _, rp := range m.RestorePoints {
		taken[rp.Name] = true
	}
	if name == "" {
		base := now.Format("2006-01-02-1504")
		name = base
		for i := 2; taken[name]; i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		return name, nil
	}
	if len(name) > maxRestoreName || !restoreNamePattern.MatchString(name) {
		return "", ValidationError{"name", fmt.Sprintf("Use up to %d letters, digits, dots, dashes or underscores, starting with a letter or digit.", maxRestoreName)}
	}
	if taken[name] {
		return "", ValidationError{"name", "This machine already has a restore point with that name."}
	}
	return name, nil
}

func CanSaveRestorePoint(m Machine, q Quota) error {
	if m.Busy != "" {
		return StateError{m.Busy + " is still in progress. Try again in a moment."}
	}
	if m.Status != StatusRunning && m.Status != StatusStopped {
		return StateError{"A restore point can only be saved while the machine is running or stopped."}
	}
	if m.RestorePointMB > 0 && !q.DiskMB.Allows(float64(m.RestorePointMB)) {
		return ValidationError{"name", fmt.Sprintf("A restore point of this machine counts %s toward your disk space, and %s is left.", gb(m.RestorePointMB), gb(int(q.DiskMB.Left())))}
	}
	return nil
}

func CanRestore(m Machine) error {
	if m.Busy != "" {
		return StateError{m.Busy + " is still in progress. Try again in a moment."}
	}
	if m.Status != StatusStopped {
		return StateError{"Stop the machine before you restore it."}
	}
	return nil
}

func CanDeleteRestorePoint(m Machine) error {
	if m.Busy != "" {
		return StateError{m.Busy + " is still in progress. Try again in a moment."}
	}
	if m.Status != StatusRunning && m.Status != StatusStopped {
		return StateError{"A restore point can only be deleted while the machine is running or stopped."}
	}
	return nil
}

func FindRestorePoint(m Machine, id string) (RestorePoint, error) {
	for _, rp := range m.RestorePoints {
		if rp.ID == id {
			return rp, nil
		}
	}
	return RestorePoint{}, ErrRestorePointNotFound
}
