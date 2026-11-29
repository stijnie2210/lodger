package cloud

import "fmt"

func NotBusy(m Machine) error {
	if m.Busy != "" {
		return StateError{m.Busy + " is still in progress. Try again in a moment."}
	}
	return nil
}

func ValidateResize(m Machine, img Image, q Quota, cpu, memoryMB int) (Size, error) {
	if err := NotBusy(m); err != nil {
		return Size{}, err
	}
	if m.Status != StatusRunning && m.Status != StatusStopped {
		return Size{}, StateError{"A machine can only be resized while it's running or stopped."}
	}
	size, err := ResolveSize(Spec{SizeID: CustomSizeID, CPU: cpu, MemoryMB: memoryMB}, img)
	if err != nil {
		return Size{}, err
	}
	if cpu == m.CPU && memoryMB == m.MemoryMB {
		return Size{}, ValidationError{"cpu", "That's the size it has now."}
	}
	if more := cpu - m.CPU; more > 0 && !q.CPU.Allows(float64(more)) {
		return Size{}, ValidationError{"cpu", fmt.Sprintf("That doesn't fit: %d more CPU is left in your quota.", int(q.CPU.Left()))}
	}
	if more := memoryMB - m.MemoryMB; more > 0 && !q.MemoryMB.Allows(float64(more)) {
		return Size{}, ValidationError{"memory", fmt.Sprintf("That doesn't fit: %s more memory is left in your quota.", gb(int(q.MemoryMB.Left())))}
	}
	return size, nil
}

func ImageByID(o Offer, id string) Image {
	for _, img := range o.Images {
		if img.ID == id {
			return img
		}
	}
	return Image{}
}
