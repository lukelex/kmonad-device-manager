//go:build darwin || windows

package platform

import (
	"os"
	"path/filepath"
)

func (defaultSystem) RuntimeDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "kmonad-device-manager", "run"), nil
}

func (defaultSystem) StateDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "kmonad-device-manager", "state"), nil
}
