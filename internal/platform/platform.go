// Package platform defines the operating-system boundary used by the manager.
// Core supervision code depends on System rather than Linux process, device,
// locking, or service-manager primitives.
package platform

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

var (
	ErrLockHeld        = errors.New("another manager instance is already running")
	ErrProcessGone     = errors.New("process no longer exists")
	ErrCommandNotFound = errors.New("command not found")
	// ErrKMonadOutputUnavailable means this platform has no manager-owned
	// KMonad output backend. Callers must report this as unavailable rather than
	// treating a model as malformed.
	ErrKMonadOutputUnavailable = errors.New("KMonad output is unavailable on this platform")
)

// FileSignature contains the metadata compared across a configuration read.
type FileSignature struct {
	Device, Inode  uint64
	Modified, Size int64
	MultipleLinks  bool
	mode           uint32
}

type Signal uint8

const (
	SignalInterrupt Signal = iota + 1
	SignalTerminate
	SignalKill
)

type Lock interface {
	Close() error
}

// APIConnection is an authenticated, same-user local API connection. Platform
// implementations must reject unauthenticated peers before returning it.
type APIConnection interface {
	SetDeadline(time.Time) error
	io.Reader
	io.Writer
	io.Closer
}

type APIListener interface {
	Accept() (APIConnection, error)
	Close() error
}

type ProcessHandle interface {
	Close() error
	processHandle()
}

// ChildProcess is a started manager child. Its platform-specific creation and
// process-group setup remain inside the platform implementation.
type ChildProcess interface {
	PID() int
	Wait() error
}

// ResourcePolicy attaches configured isolation to a newly started mapping.
// A nil policy means no isolation was requested. A successful attachment
// returns a release function owned by the supervisor until child teardown.
type ResourcePolicy func(name string, pid int) (release func() error, err error)

type ProcessInfo struct {
	Handle    ProcessHandle
	StartTick uint64
	GroupID   int
	// ActivationTimeout includes any backend handshake before health can
	// be observed. Zero uses the manager's normal exec observation window.
	ActivationTimeout time.Duration
}

// KeyboardDevice contains platform discovery metadata. Identity and NodePath
// are private to the manager and must never be exposed directly to API or CLI
// clients.
type KeyboardDevice struct {
	sysfsPath         string
	Identity          string
	FallbackIdentity  string
	IdentityStability string
	NodePath          string
	// CaptureInput is private native configuration, never public inventory.
	CaptureInput     string `json:"-"`
	ambiguousBinding string
	// Virtual is true when the platform can establish that this input device is
	// virtual rather than backed by a physical keyboard. It is discovery-only
	// metadata; the manager decides the public semantic device role.
	Virtual      bool
	Availability DeviceAvailability
	DisplayName  string
	Vendor       string
	Product      string
	Serial       string
}

// USBKeyboardParent describes the active USB interfaces on one physical unit.
// Identity is private topology data and must not be sent to clients.
type USBKeyboardParent struct {
	Identity        string
	Name            string
	InterfaceNumber string
	Interfaces      []USBInterface
}

type USBInterface struct {
	Number   string `json:"number"`
	Class    string `json:"class"`
	Subclass string `json:"subclass"`
	Protocol string `json:"protocol"`
}

type DeviceAvailability string

const (
	DeviceConnected    DeviceAvailability = "connected"
	DeviceDisconnected DeviceAvailability = "disconnected"
	DeviceInaccessible DeviceAvailability = "inaccessible"
	DeviceUnsupported  DeviceAvailability = "unsupported"
)

// KeypressObserver waits for the next non-repeat key press on one input node.
// The node path is manager-private and must not be exposed to clients. Each
// successful wait consumes the observer and closes its node.
type KeypressObserver interface {
	WaitForKeypress(context.Context) error
	// WaitForKeyCode waits for the next non-repeat press of one specific key
	// code, discarding every other event.
	WaitForKeyCode(context.Context, KeyCode) error
}

// Features describes implemented operations, independent of current permissions
// and connected hardware. The zero value advertises no backend support.
type Features struct {
	// SharedSupervision permits explicitly shared capture only.
	// It does not authorize device-bound operations.
	SharedSupervision                           bool
	Description                                 string
	Discovery, Identification, InputScan        bool
	Validation, Rendering, Adoption, DeviceFile bool
	PerDevice, IndependentKeyboards, Hotplug    bool
}

type ReadinessCheck struct {
	Ready   bool
	Summary string
}

// KMonadForms lists the native forms owned by the adapter. Only ExactInput
// accepts a quoted selector for a single device. A product or session-wide
// capture must never be interpreted as an exact binding, even if there is
// currently only one keyboard connected.
type KMonadForms struct {
	SerialInput string
	ExactInput  string
	SharedInput string
	SharedName  bool
	Output      string
}

func (forms KMonadForms) Owns(symbol string) bool {
	return symbol != "" && (symbol == forms.SerialInput || symbol == forms.ExactInput || symbol == forms.SharedInput || symbol == forms.Output)
}

// System is the complete OS-facing surface used by manager core code. New
// platform-dependent behavior belongs behind this interface and its per-OS
// implementations, never in reconciliation or API/domain code.
type System interface {
	KMonadForms() KMonadForms
	Features() Features
	Readiness() []ReadinessCheck
	Supported() bool
	Platform() string
	PlatformVersion() string
	Backend() string
	BackendVersion() string
	HasBundledEngine() bool
	SystemKMonadAvailable() bool
	Engine() (command, source string)
	KMonadAvailable(command string) bool
	KMonadHelp(context.Context, string) (string, error)
	StartControlled(string, []string, *os.File, io.Writer, io.Writer) (ChildProcess, error)
	ReportContext(context.Context, []string, func(string)) error
	ReporterSources() (bool, bool)
	ReportFocus(context.Context, []TitleRule, func(string)) error
	ReportMouse(context.Context, string, time.Duration, func(string)) error
	KMonadVersion(ctx context.Context, command string) (string, error)
	RuntimeDir() (string, error)
	ConfigHome() string
	EnsurePrivateDirectory(path string) error
	PrepareStateDirectory(path string) error
	CommitFile(staged, path string) error
	ReadStateFile(path string) ([]byte, error)
	RemoveState(path string, recursive bool) error
	StateDir() (string, error)
	AcquireLock() (Lock, string, error)
	APISocketPath() (string, error)
	DialAPISocket(path string) (APIConnection, error)

	DeviceAvailability(path string) DeviceAvailability
	WorldWritable(path string) (bool, error)
	DeviceID(path string) (string, error)
	FileSignature(path string) (FileSignature, error)
	ListKeyboards() ([]KeyboardDevice, error)
	KeyboardParent(KeyboardDevice) USBKeyboardParent
	KeypressObserver(path string) (KeypressObserver, error)
	// KeyCapabilities returns physical keys without grabbing the keyboard or
	// consuming events. An unavailable capability set is not an empty set.
	KeyCapabilities(path string) ([]KeyCode, error)
	RenderKMonadInput(path string) (string, error)
	// RenderKMonadDefcfg produces the complete platform-owned configuration
	// header for a private input node and manager-selected output identity.
	RenderKMonadDefcfg(inputPath, outputName string) (string, error)
	StartKMonad(command string, arguments []string, stdout, stderr io.Writer) (ChildProcess, error)

	ConfigureChild(command *exec.Cmd)
	TerminationSignals() []os.Signal
	ManagerProcessExists(pid int) bool
	PIDExists(pid int) bool
	ProcessStartTime(pid int) uint64
	ProcessResponsive(pid int) bool
	ProcessCommandLine(pid int) string
	ProcessMatchesCommand(pid int, command, config string) bool
	StartedProcess(pid int) ProcessInfo
	// SignalChild targets only the original child and its owned descendants.
	SignalChild(pid int, info ProcessInfo, signal Signal) error
	// CleanupDescendants runs after Wait; the original PID may already be reused.
	CleanupDescendants(pid int, info ProcessInfo) error
	ResourcePolicy() ResourcePolicy
	UserServiceStatus(name string) (available, enabled, active bool)
	ListenAPISocket(path string) (APIListener, error)

	NotifyReady()
	NotifyProgress()
	WatchdogInterval() time.Duration
}

func Default() System {
	return defaultSystem{}
}

// TitleRule selects a configured alias without forwarding window titles.
type TitleRule struct {
	App     string `json:"app"`
	Pattern string `json:"pattern"`
	Alias   string `json:"alias"`
}
