//go:build darwin

package platform

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// defaultSystem identifies macOS explicitly while its native backend remains
// unavailable. Do not set Supported true until a complete macOS backend exists.
type defaultSystem struct{ unsupportedSystem }

func (defaultSystem) KMonadForms() KMonadForms {
	return KMonadForms{SharedInput: "iokit-name", SharedName: true, Output: "kext"}
}

func (defaultSystem) Platform() string { return "darwin" }
func (defaultSystem) Backend() string  { return "darwin-iokit-shared" }

func socketCredentials(fd int) (*unix.Xucred, error) {
	return unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
}

func (system defaultSystem) APISocketPath() (string, error) {
	dir, err := system.RuntimeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "api.sock"), nil
}
