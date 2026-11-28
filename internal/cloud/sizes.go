package cloud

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

func SizeByID(id string) (Size, bool) {
	for _, s := range presets {
		if s.ID == id {
			return s, true
		}
	}
	return Size{}, false
}
