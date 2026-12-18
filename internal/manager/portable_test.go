//go:build linux || darwin || windows

package manager

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

// Exercise real snapshot storage and supervision without OS devices, shell
// scripts, or a running API. Only the device and child are simulated.
type portableHost struct {
	platform.System
	source, validated, launched string
	exit                        chan error
	connected                   bool
}

type portableChild struct{ exit chan error }

type pendingHost struct {
	*portableHost
	ready   bool
	readyAt time.Time
}

func (h *pendingHost) ProcessResponsive(int) bool {
	return h.ready && !time.Now().Before(h.readyAt)
}

func TestPortablePendingActivation(t *testing.T) {
	previous := host
	h := &pendingHost{portableHost: &portableHost{System: previous, launched: "snapshot"}}
	host = h
	defer func() { host = previous }()
	m := &manager{kmonadCommand: "fixture", managedConfigDir: t.TempDir()}
	cfg := managedConfiguration{ID: "cfg_test", Enabled: true, ContentRevision: 2, ActiveRevision: 1}
	path := m.managedConfigurationPath(cfg)
	m.states = map[string]*configState{path: {phase: phaseRunning, process: &processState{
		pid: 42, launchPath: h.launched, info: h.StartedProcess(42), done: make(chan struct{}),
	}}}
	if runtime := m.runtimeForConfiguration(path, "", true); runtime.Phase == RuntimeRunning || runtime.Healthy {
		t.Fatalf("unacknowledged adapter advertised as active: %+v", runtime)
	}
	if m.waitForManagedActivation(path, 150*time.Millisecond) {
		t.Fatal("confirmed before the lease was acknowledged")
	}
	h.ready = true
	h.readyAt = time.Now().Add(600 * time.Millisecond)
	m.states[path].process.info.ActivationTimeout = 2 * time.Second
	if !m.waitForManagedActivation(path, 500*time.Millisecond) || m.runtimeForConfiguration(path, "", true).Phase != RuntimeRunning {
		t.Fatal("acknowledged adapter failed activation")
	}
}

func TestPortableStateCommit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := host.PrepareStateDirectory(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "active.json")
	for _, revision := range []string{"previous", "current"} {
		if err := writeAtomicPrivateFile(path, []byte(revision), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := host.CommitFile(filepath.Join(dir, "missing"), path); err == nil {
		t.Fatal("commit of missing stage succeeded")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "current" {
		t.Fatalf("lost committed revision: %s, %v", data, err)
	}
	if err := host.RemoveState(path, false); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("leftover state: %v, %v", entries, err)
	}
}

type inventoryFixture struct{ unsupportedTestSystem }

func (inventoryFixture) Features() platform.Features { return platform.Features{Discovery: true} }
func (inventoryFixture) ListKeyboards() ([]platform.KeyboardDevice, error) {
	return []platform.KeyboardDevice{
		{Identity: "private-A", DisplayName: "Same", Availability: platform.DeviceUnsupported},
		{Identity: "private-B", DisplayName: "Same", Availability: platform.DeviceUnsupported},
	}, nil
}

func TestPortableInventoryWithoutService(t *testing.T) {
	previous := host
	host = inventoryFixture{unsupportedTestSystem{previous}}
	t.Cleanup(func() { host = previous })
	output := captureStdout(t, func() {
		if code := Run(context.Background(), []string{"devices", "--json"}, "test"); code != 0 {
			t.Fatalf("inventory exit %d", code)
		}
	})
	var result deviceRegistryFile
	if err := json.Unmarshal([]byte(output), &result); err != nil || len(result.Devices) != 2 || strings.Contains(output, "private-") {
		t.Fatalf("unexpected inventory: %s", output)
	}
	if result.Devices[0].ID == result.Devices[1].ID || result.Devices[0].Availability != DeviceUnsupported {
		t.Fatalf("misrepresented same-name keyboards: %s", output)
	}
	for _, args := range [][]string{{"devices", "--tree", "--json"}, {"--json"}} {
		output := captureStderr(t, func() {
			if code := Run(context.Background(), args, "test"); code != 2 {
				t.Fatalf("unexpected exit %d", code)
			}
		})
		if !strings.Contains(output, "unsupported_platform") {
			t.Fatal(output)
		}
	}
}

type syntaxFixture struct{ platform.System }

func (syntaxFixture) Features() platform.Features { return platform.Features{DeviceFile: true} }

func (syntaxFixture) KMonadForms() platform.KMonadForms {
	return platform.KMonadForms{ExactInput: "unit", SharedInput: "product", Output: "sink"}
}

func TestPortableBindingScope(t *testing.T) {
	previous := host
	host = syntaxFixture{previous}
	t.Cleanup(func() { host = previous })
	for _, form := range []string{`product "keyboard"`, `product`, `device-file "foreign"`} {
		content := []byte(`(defcfg input (` + form + `))`)
		if target, err := deviceFileFromData(content); target != "" || err != nil {
			t.Fatalf("%s: unexpected selector %q, %v", form, target, err)
		}
		if _, err := managedModelFromExternal(content, "id"); err == nil {
			t.Fatalf("adopted non-exact binding %s", form)
		}
	}
	content := []byte(`(defcfg input (unit "keyboard")) (defsrc a)`)
	if target, err := deviceFileFromData(content); target != "keyboard" || err != nil {
		t.Fatalf("exact selector %q, %v", target, err)
	}
	if model, err := managedModelFromExternal(content, "id"); err != nil || model.Behavior != "(defsrc a)" {
		t.Fatalf("adoption: %+v, %v", model, err)
	}
	for _, form := range []string{"unit", "product", "sink"} {
		if !containsManagerOwnedConfiguration("(" + form + ")") {
			t.Fatalf("allowed native %s in behavior", form)
		}
	}
}

func (c portableChild) PID() int    { return 42 }
func (c portableChild) Wait() error { return <-c.exit }

func (h *portableHost) DeviceAvailability(string) platform.DeviceAvailability {
	if !h.connected {
		return platform.DeviceDisconnected
	}
	return platform.DeviceConnected
}
func (*portableHost) DeviceID(string) (string, error) { return "keyboard", nil }
func (*portableHost) StartedProcess(int) platform.ProcessInfo {
	return platform.ProcessInfo{StartTick: 1, GroupID: 42}
}
func (*portableHost) ProcessStartTime(int) uint64 { return 1 }
func (h *portableHost) ProcessMatchesCommand(pid int, command, path string) bool {
	return pid == 42 && command == "fixture" && path == h.launched
}
func (h *portableHost) SignalChild(pid int, info platform.ProcessInfo, signal platform.Signal) error {
	if pid != 42 || info.GroupID != 42 || signal != platform.SignalTerminate {
		return errors.New("unexpected stop")
	}
	close(h.exit)
	return nil
}

func (h *portableHost) StartKMonad(_ string, args []string, _, _ io.Writer) (platform.ChildProcess, error) {
	path := args[len(args)-1]
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	h.exit = make(chan error, 1)
	if len(args) == 2 && args[0] == "--dry-run" {
		h.validated = path
		if err := os.WriteFile(h.source, []byte("edited during validation"), 0o600); err != nil {
			return nil, err
		}
		if string(data) != "valid" {
			h.exit <- errors.New("invalid mapping")
		}
		close(h.exit)
	} else {
		h.launched = path
		if string(data) != "valid" {
			return nil, errors.New("launched unvalidated bytes")
		}
	}
	return portableChild{h.exit}, nil
}

func TestPortableValidatedLaunch(t *testing.T) {
	for _, tc := range []struct {
		name, data        string
		connected, launch bool
	}{
		{"source changed", "valid", true, true},
		{"invalid", "bad", true, false},
		{"unplugged before launch", "valid", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, key := range []string{"HOME", "LOCALAPPDATA", "XDG_RUNTIME_DIR"} {
				t.Setenv(key, root)
			}
			previous := host
			h := &portableHost{System: previous, source: filepath.Join(root, "keyboard.kbd"), connected: tc.connected}
			host = h
			t.Cleanup(func() { host = previous })
			if err := os.WriteFile(h.source, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			m := testManager(t, root, "fixture")
			released := 0
			m.resourcePolicy = func(string, int) (func() error, error) {
				return func() error { released++; return nil }, nil
			}
			state := &configState{phase: phaseDiscovered, deviceID: "keyboard"}
			m.startConfig(h.source, state, time.Now(), "target", "rev1", []byte(tc.data), nil)
			if h.validated == "" || h.validated == h.source {
				t.Fatalf("expected a validation snapshot: %+v", state)
			}
			if tc.launch {
				if state.process == nil || h.launched != h.validated {
					t.Fatalf("did not run the validated snapshot: %+v", state)
				}
				m.stopProcess(h.source, state, time.Now().Add(time.Second))
				if released != 1 || state.process != nil {
					t.Fatal("child resources were not released exactly once")
				}
			} else if h.launched != "" || state.process != nil {
				t.Fatal("launched an invalid or disconnected mapping")
			}
			if _, err := os.Stat(h.validated); !os.IsNotExist(err) {
				t.Fatalf("snapshot cleanup: %v", err)
			}
		})
	}
}
