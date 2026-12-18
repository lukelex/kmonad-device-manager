//go:build darwin

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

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

func (defaultSystem) PlatformVersion() string {
	version, _ := unix.Sysctl("kern.osproductversion")
	return version
}

func (defaultSystem) BackendVersion() string {
	version, _ := unix.Sysctl("kern.osrelease")
	return version
}

func (defaultSystem) UserServiceStatus(string) (bool, bool, bool) {
	const label = "io.github.lukelex.kmonad-device-manager"
	home, err := os.UserHomeDir()
	if err != nil {
		return false, false, false
	}
	_, installed := os.Stat(filepath.Join(home, "Library", "LaunchAgents", label+".plist"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/bin/launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), label)).Output()
	return !os.IsNotExist(err), installed == nil, err == nil && strings.Contains(string(output), "state = running")
}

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
