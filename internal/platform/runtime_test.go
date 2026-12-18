//go:build linux || darwin || windows

package platform

import (
	"errors"
	"testing"
)

func TestPortableExclusiveRuntimeLock(t *testing.T) {
	base := t.TempDir()
	for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_RUNTIME_DIR"} {
		t.Setenv(key, base)
	}
	system := Default()
	lock, path, err := system.AcquireLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if second, _, err := system.AcquireLock(); !errors.Is(err, ErrLockHeld) {
		if second != nil {
			second.Close()
		}
		t.Fatalf("second manager: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	next, nextPath, err := system.AcquireLock()
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if nextPath != path {
		t.Fatalf("lock moved from %s to %s", path, nextPath)
	}
}
