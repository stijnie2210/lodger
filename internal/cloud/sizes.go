package cloud

import "fmt"

const (
	CustomSizeID     = "custom"
	memoryStepMB     = 512
	defaultMinMemory = 512
)

var presets = []Size{
	{ID: "xs", Name: "Tiny", CPU: 1, MemoryMB: 1024},
	{ID: "s", Name: "Small", CPU: 1, MemoryMB: 2048},
	{ID: "m", Name: "Medium", CPU: 2, MemoryMB: 4096},
	{ID: "l", Name: "Large", CPU: 4, MemoryMB: 8192},
	{ID: "xl", Name: "Extra large", CPU: 8, MemoryMB: 16384},
}

func Sizes(q Quota) []Size {
	out := make([]Size, len(presets))
	for i, s := range presets {
		s.Fits = q.CPU.Allows(float64(s.CPU)) && q.MemoryMB.Allows(float64(s.MemoryMB)) && q.VMs.Allows(1)
		out[i] = s
	}
	return out
}

func ResolveSize(spec Spec, img Image) (Size, error) {
	if spec.SizeID != CustomSizeID {
		s, ok := SizeByID(spec.SizeID)
		if !ok {
			return Size{}, ValidationError{"sizeId", "Pick one of the sizes."}
		}
		return s, nil
	}
	l := img.Limits
	minCPU := max(1, l.MinCPU)
	if spec.CPU < minCPU {
		return Size{}, ValidationError{"cpu", fmt.Sprintf("Use at least %d CPU for this image.", minCPU)}
	}
	if l.MaxCPU > 0 && spec.CPU > l.MaxCPU {
		return Size{}, ValidationError{"cpu", fmt.Sprintf("This image allows at most %d CPU.", l.MaxCPU)}
	}
	minMem := max(defaultMinMemory, l.MinMemoryMB)
	if spec.MemoryMB%memoryStepMB != 0 {
		return Size{}, ValidationError{"memory", "Choose memory in steps of 0.5 GB."}
	}
	if spec.MemoryMB < minMem {
		return Size{}, ValidationError{"memory", fmt.Sprintf("Use at least %s of memory for this image.", gb(minMem))}
	}
	if l.MaxMemoryMB > 0 && spec.MemoryMB > l.MaxMemoryMB {
		return Size{}, ValidationError{"memory", fmt.Sprintf("This image allows at most %s of memory.", gb(l.MaxMemoryMB))}
	}
	size := Size{ID: CustomSizeID, Name: "Custom", CPU: spec.CPU, MemoryMB: spec.MemoryMB, Fits: true}
	if spec.DiskGB > 0 {
		if !l.DiskResizable {
			msg := "The disk size of this image can't be changed here."
			if l.DiskNote != "" {
				msg = l.DiskNote
			}
			return Size{}, ValidationError{"disk", msg}
		}
		if spec.DiskGB*1024 < l.MinDiskMB {
			return Size{}, ValidationError{"disk", fmt.Sprintf("The disk can't be smaller than the image, %s.", gb(l.MinDiskMB))}
		}
		size.DiskMB = spec.DiskGB * 1024
	}
	return size, nil
}

func gb(mb int) string {
	g := float64(mb) / 1024
	if g == float64(int(g)) {
		return fmt.Sprintf("%d GB", int(g))
	}
	return fmt.Sprintf("%.1f GB", g)
}

func SizeByID(id string) (Size, bool) {
	for _, s := range presets {
		if s.ID == id {
			return s, true
		}
	}
	return Size{}, false
}
