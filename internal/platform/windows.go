//go:build windows

package platform

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// defaultSystem identifies Windows explicitly while its native backend remains
// unavailable. Do not set Supported true until a complete Windows backend exists.
type defaultSystem struct{ unsupportedSystem }

func (defaultSystem) Platform() string { return "windows" }
func (defaultSystem) Backend() string  { return "windows-unavailable" }

type windowsLock struct{ handle windows.Handle }

func (lock *windowsLock) Close() error {
	if lock.handle == windows.InvalidHandle {
		return nil
	}
	err := windows.CloseHandle(lock.handle)
	lock.handle = windows.InvalidHandle
	return err
}

func (system defaultSystem) AcquireLock() (Lock, string, error) {
	base, err := system.RuntimeDir()
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, "", err
	}
	path := filepath.Join(base, "kmonad-device-manager.lock")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, "", err
	}
	// No sharing: ownership ends when the process closes the handle or exits.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, "", ErrLockHeld
	}
	if err != nil {
		return nil, "", err
	}
	return &windowsLock{handle: h}, path, nil
}
