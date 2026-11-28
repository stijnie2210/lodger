package cloud

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

func ParseAuthorizedKeys(text, source string) []SSHKey {
	var keys []SSHKey
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.HasPrefix(fields[0], "ssh-") && !strings.HasPrefix(fields[0], "ecdsa-") && !strings.HasPrefix(fields[0], "sk-") {
			continue
		}
		label := fields[0]
		if len(fields) > 2 {
			label = strings.Join(fields[2:], " ")
		}
		sum := sha256.Sum256([]byte(fields[0] + " " + fields[1]))
		keys = append(keys, SSHKey{
			ID:     hex.EncodeToString(sum[:8]),
			Label:  label,
			Source: source,
			Public: fields[0] + " " + fields[1] + commentSuffix(fields),
		})
	}
	return keys
}

func commentSuffix(fields []string) string {
	if len(fields) > 2 {
		return " " + strings.Join(fields[2:], " ")
	}
	return ""
}

func LocalKeys(home string) []SSHKey {
	paths, _ := filepath.Glob(filepath.Join(home, ".ssh", "*.pub"))
	var keys []SSHKey
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		keys = append(keys, ParseAuthorizedKeys(string(data), "~/.ssh/"+filepath.Base(p))...)
	}
	return keys
}

func MergeKeys(lists ...[]SSHKey) []SSHKey {
	seen := map[string]bool{}
	var out []SSHKey
	for _, l := range lists {
		for _, k := range l {
			if seen[k.ID] {
				continue
			}
			seen[k.ID] = true
			out = append(out, k)
		}
	}
	return out
}
