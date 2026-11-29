package cloud

import (
	"fmt"
	"strings"
)

const ForcingOff = "Forcing it off"

func KeptDisks(m Machine) []string {
	var out []string
	for _, d := range m.Disks {
		if d.Kept {
			out = append(out, d.Name)
		}
	}
	return out
}

func NotDeleted(name string, kept []string) StateError {
	what := "Its disk " + kept[0] + " is"
	if len(kept) > 1 {
		what = "Its disks " + strings.Join(kept, ", ") + " are"
	}
	return StateError{fmt.Sprintf("%s didn't shut down, so Lodger didn't delete it. %s kept after deleting, so Lodger won't cut the power on it. Try again, or shut it down from inside the machine.", name, what)}
}
