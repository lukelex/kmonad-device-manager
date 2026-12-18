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

// Shared capture does not imply support for exact physical selectors.
type defaultSystem struct{ unsupportedSystem }

func (defaultSystem) KMonadForms() KMonadForms {
	return KMonadForms{SerialInput: serialInput, SharedInput: "iokit-name", SharedName: true, Output: "kext"}
}

func (defaultSystem) Platform() string { return "darwin" }
func (defaultSystem) Backend() string  { return "darwin-iokit-shared" }

func captureChecks() []ReadinessCheck {
	var checks []ReadinessCheck
	if hidObservation {
		ready := inputMonitoring()
		checks = append(checks, ReadinessCheck{Ready: ready, Summary: fmt.Sprintf("Input Monitoring for the diagnostic process: %t (check Privacy & Security separately for the capture executable)", ready)})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, _ := exec.CommandContext(ctx, "/usr/bin/systemextensionsctl", "list").Output()
	driver := false
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.Contains(line, "Karabiner") && strings.Contains(line, "VirtualHIDDevice") && strings.Contains(line, "[activated enabled]") {
			driver = true
		}
	}
	daemon := exec.CommandContext(ctx, "/usr/bin/pgrep", "-f", "/Karabiner-VirtualHIDDevice-Daemon$").Run() == nil
	checks = append(checks, ReadinessCheck{Ready: driver, Summary: fmt.Sprintf("Karabiner virtual HID system extension activated and enabled: %t", driver)}, ReadinessCheck{Ready: daemon, Summary: fmt.Sprintf("Karabiner virtual HID daemon running: %t", daemon)})
	if os.Getenv("KMONAD_COMMAND") == launchRoot+"/kdm-launch" {
		info, err := os.Stat(launchSocket)
		ready := err == nil && info.Mode()&os.ModeSocket != 0 && consoleOwner(os.Getuid())
		checks = append(checks, ReadinessCheck{Ready: ready, Summary: fmt.Sprintf("Privileged launch socket present in active console session: %t", ready)})
	}
	return checks
}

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
