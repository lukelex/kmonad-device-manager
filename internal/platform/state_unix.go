//go:build linux || darwin

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Unlike a snapshot workspace, an existing owned state directory may be
// tightened on upgrade. Do not follow links or change another user's mode.
func (defaultSystem) PrepareStateDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("expected a state directory owned by the manager user: %s", path)
	}
	return os.Chmod(path, 0o700)
}

func (defaultSystem) ReadStateFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (defaultSystem) CommitFile(staged, path string) error {
	if err := os.Rename(staged, path); err != nil {
		return err
	}
	return syncParent(path)
}

func (defaultSystem) RemoveState(path string, recursive bool) error {
	remove := os.Remove
	if recursive {
		remove = os.RemoveAll
	}
	if err := remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncParent(path)
}

func syncParent(path string) error {
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}
