package cloud

import "fmt"

const maxDiskGB = 4096

func CanChangeDisks(s Status) error {
	if s != StatusRunning && s != StatusStopped {
		return StateError{"Disks can only be added or removed while the machine is running or stopped."}
	}
	return nil
}

func ValidateDisk(sizeGB int, q Quota) error {
	if sizeGB < 1 || sizeGB > maxDiskGB {
		return ValidationError{"sizeGB", fmt.Sprintf("Choose a whole number of GB, from 1 to %d.", maxDiskGB)}
	}
	if !q.DiskMB.Allows(float64(sizeGB * 1024)) {
		return ValidationError{"sizeGB", fmt.Sprintf("That doesn't fit: %s of disk space is left in your quota.", gb(int(q.DiskMB.Left())))}
	}
	return nil
}
