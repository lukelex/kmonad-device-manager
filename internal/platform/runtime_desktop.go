//go:build darwin || windows

package platform

import (
	"os"
	"path/filepath"
)

func (system defaultSystem) RuntimeDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	// Snapshot probing precedes lock acquisition. Establish the private
	// parent before either operation can create files under it.
	dir := filepath.Join(base, "kmonad-device-manager", "run")
	if err := system.EnsurePrivateDirectory(dir); err != nil {
		return "", err
	}
	return dir, nil
}

func (defaultSystem) StateDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "kmonad-device-manager", "state"), nil
}
