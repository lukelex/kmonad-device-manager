//go:build !linux

package platform

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// unsupportedSystem provides the explicit unavailable behavior shared by
// non-Linux platform descriptors. Platform-specific files identify the host,
// but must not advertise native functionality before implementing its complete
// discovery, rendering, supervision, diagnostics, and integration contract.
type unsupportedSystem struct{}

func (unsupportedSystem) Supported() bool             { return false }
func (unsupportedSystem) PlatformVersion() string     { return "" }
func (unsupportedSystem) BackendVersion() string      { return "" }
func (unsupportedSystem) KMonadAvailable(string) bool { return false }
func (unsupportedSystem) KMonadHelp(context.Context, string) (string, error) {
	return "", unsupported()
}
func (unsupportedSystem) StartControlled(string, []string, *os.File, io.Writer, io.Writer) (ChildProcess, error) {
	return nil, unsupported()
}
func (unsupportedSystem) ReportContext(context.Context, []string, func(string)) error {
	return unsupported()
}
func (unsupportedSystem) ReporterSources() (bool, bool) { return false, false }
func (unsupportedSystem) ReportFocus(context.Context, []TitleRule, func(string)) error {
	return unsupported()
}
func (unsupportedSystem) ReportMouse(context.Context, string, time.Duration, func(string)) error {
	return unsupported()
}
func (unsupportedSystem) KMonadVersion(context.Context, string) (string, error) {
	return "", unsupported()
}
func (unsupportedSystem) StartKMonad(string, []string, io.Writer, io.Writer) (ChildProcess, error) {
	return nil, unsupported()
}
func (unsupportedSystem) ConfigureChild(*exec.Cmd) {}

type unsupportedLock struct{}

func (unsupportedLock) Close() error { return nil }

type unsupportedProcessHandle struct{}

func (unsupportedProcessHandle) Close() error   { return nil }
func (unsupportedProcessHandle) processHandle() {}

func unsupported() error { return fmt.Errorf("this platform is unsupported") }

func (unsupportedSystem) ConfigHome() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ".config"
	}
	return dir
}

func (unsupportedSystem) RuntimeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "kmonad-device-manager"), nil
}
func (unsupportedSystem) StateDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "state", "kmonad-device-manager"), nil
}
func (unsupportedSystem) AcquireLock() (Lock, string, error)           { return nil, "", unsupported() }
func (unsupportedSystem) APISocketPath() (string, error)               { return "", unsupported() }
func (unsupportedSystem) DialAPISocket(string) (APIConnection, error)  { return nil, unsupported() }
func (unsupportedSystem) DeviceAvailability(string) DeviceAvailability { return DeviceUnsupported }
func (unsupportedSystem) WorldWritable(string) (bool, error)           { return false, unsupported() }
func (unsupportedSystem) DeviceID(string) (string, error)              { return "", unsupported() }
func (unsupportedSystem) FileSignature(string) (FileSignature, error) {
	return FileSignature{}, unsupported()
}

func (s FileSignature) WorldWritable() bool                               { return s.mode&2 != 0 }
func (unsupportedSystem) ListKeyboards() ([]KeyboardDevice, error)        { return nil, unsupported() }
func (unsupportedSystem) KeyboardParent(KeyboardDevice) USBKeyboardParent { return USBKeyboardParent{} }
func (unsupportedSystem) KeypressObserver(string) (KeypressObserver, error) {
	return nil, unsupported()
}
func (unsupportedSystem) KeyCapabilities(string) ([]KeyCode, error) { return nil, unsupported() }
func (unsupportedSystem) RenderKMonadInput(string) (string, error)  { return "", unsupported() }
func (unsupportedSystem) RenderKMonadDefcfg(string, string) (string, error) {
	return "", ErrKMonadOutputUnavailable
}
func (unsupportedSystem) TerminationSignals() []os.Signal                { return []os.Signal{os.Interrupt} }
func (unsupportedSystem) ManagerProcessExists(int) bool                  { return false }
func (unsupportedSystem) PIDExists(int) bool                             { return false }
func (unsupportedSystem) ProcessStartTime(int) uint64                    { return 0 }
func (unsupportedSystem) ProcessResponsive(int) bool                     { return false }
func (unsupportedSystem) ProcessCommandLine(int) string                  { return "" }
func (unsupportedSystem) ProcessMatchesCommand(int, string, string) bool { return false }
func (unsupportedSystem) StartedProcess(int) ProcessInfo                 { return ProcessInfo{} }
func (unsupportedSystem) SignalChild(int, ProcessInfo, Signal) error     { return unsupported() }
func (unsupportedSystem) CleanupDescendants(int, ProcessInfo) error      { return unsupported() }
func (unsupportedSystem) ResourcePolicy() ResourcePolicy                 { return nil }
func (unsupportedSystem) UserServiceStatus(string) (bool, bool, bool) {
	return false, false, false
}
func (unsupportedSystem) ListenAPISocket(string) (APIListener, error) { return nil, unsupported() }
func (unsupportedSystem) NotifyReady()                                {}
func (unsupportedSystem) NotifyProgress()                             {}
func (unsupportedSystem) WatchdogInterval() time.Duration             { return 0 }

type unsupportedKeypressObserver struct{}

func (unsupportedKeypressObserver) WaitForKeypress(context.Context) error { return unsupported() }
func (unsupportedKeypressObserver) WaitForKeyCode(context.Context, KeyCode) error {
	return unsupported()
}

func (unsupportedSystem) Features() Features          { return Features{} }
func (unsupportedSystem) Readiness() []ReadinessCheck { return nil }
