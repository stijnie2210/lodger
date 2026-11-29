package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lodger", "token")
	first, err := loadToken(path)
	if err != nil || len(first) < 40 {
		t.Fatalf("a new token of 32 random bytes: %q %v", first, err)
	}
	info, _ := os.Stat(path)
	dir, _ := os.Stat(filepath.Dir(path))
	if info.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
		t.Errorf("file %v, folder %v; want 600 and 700", info.Mode().Perm(), dir.Mode().Perm())
	}
	if again, err := loadToken(path); err != nil || again != first {
		t.Errorf("the token survives a restart: %q %v", again, err)
	}
	other, _ := loadToken(filepath.Join(t.TempDir(), "token"))
	if other == first {
		t.Error("tokens are random")
	}
	os.Chmod(path, 0o644)
	if _, err := loadToken(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("a token others can read is refused: %v", err)
	}
	short := filepath.Join(t.TempDir(), "short")
	os.WriteFile(short, []byte("abc\n"), 0o600)
	if _, err := loadToken(short); err == nil {
		t.Error("a short token is refused")
	}
}
