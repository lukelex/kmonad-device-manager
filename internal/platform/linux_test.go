//go:build linux

package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"encoding/binary"

	"golang.org/x/sys/unix"
)

type fixtureInputBackend struct {
	keyboards    []KeyboardDevice
	observer     KeypressObserver
	capabilities []KeyCode
}

func (backend fixtureInputBackend) ListKeyboards() ([]KeyboardDevice, error) {
	return backend.keyboards, nil
}

func (backend fixtureInputBackend) KeypressObserver(string) (KeypressObserver, error) {
	return backend.observer, nil
}

func (backend fixtureInputBackend) KeyCapabilities(string) ([]KeyCode, error) {
	return backend.capabilities, nil
}

type fixtureKeypressObserver struct{}

func (fixtureKeypressObserver) WaitForKeypress(context.Context) error { return nil }
func (fixtureKeypressObserver) WaitForKeyCode(context.Context, KeyCode) error {
	return nil
}

func TestConfigureCgroupCleansEachFailedFileOperation(t *testing.T) {
	previousStat := cgroupStat
	previousWrite := cgroupWriteFile
	defer func() {
		cgroupStat = previousStat
		cgroupWriteFile = previousWrite
	}()
	cgroupStat = func(string) (os.FileInfo, error) { return nil, nil }

	for _, failedFile := range []string{"memory.max", "cpu.max", "cgroup.procs"} {
		t.Run(failedFile, func(t *testing.T) {
			root := t.TempDir()
			cgroupWriteFile = func(path string, data []byte, perm os.FileMode) error {
				if filepath.Base(path) == failedFile {
					return errors.New("injected cgroup write failure")
				}
				return nil
			}
			if _, err := (defaultSystem{}).configureCgroup(root, "keyboard.kbd", 1234, "64M", "50000 100000"); err == nil {
				t.Fatal("injected cgroup failure unexpectedly succeeded")
			}
			if _, err := os.Stat(filepath.Join(root, "keyboard.kbd")); !os.IsNotExist(err) {
				t.Fatalf("failed cgroup setup leaked its directory: %v", err)
			}
		})
	}
}

func TestAPISocketPathUsesPrivateServiceDirectory(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	if _, err := (defaultSystem{}).APISocketPath(); err == nil {
		t.Fatal("group-accessible runtime directory was accepted")
	}
	if err := os.Chmod(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	path, err := (defaultSystem{}).APISocketPath()
	if err != nil {
		t.Fatal(err)
	}
	wanted := filepath.Join(runtime, "kmonad-device-manager", "api.sock")
	if path != wanted {
		t.Fatalf("unexpected API socket path: %q", path)
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("API directory was not secured: %v, %v", info, err)
	}
}

func TestDeviceAvailabilityDistinguishesUnavailableStates(t *testing.T) {
	if got := (defaultSystem{}).DeviceAvailability("/dev/null"); got != DeviceConnected {
		t.Fatalf("character-device availability = %q, want %q", got, DeviceConnected)
	}
	if got := (defaultSystem{}).DeviceAvailability(filepath.Join(t.TempDir(), "missing")); got != DeviceDisconnected {
		t.Fatalf("missing device availability = %q, want %q", got, DeviceDisconnected)
	}
	regularFile := filepath.Join(t.TempDir(), "regular")
	if err := os.WriteFile(regularFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := (defaultSystem{}).DeviceAvailability(regularFile); got != DeviceUnsupported {
		t.Fatalf("regular-file availability = %q, want %q", got, DeviceUnsupported)
	}

	previousStat := deviceStat
	deviceStat = func(string) (syscall.Stat_t, error) { return syscall.Stat_t{}, errors.New("permission denied") }
	t.Cleanup(func() { deviceStat = previousStat })
	if got := (defaultSystem{}).DeviceAvailability("/dev/input/event0"); got != DeviceInaccessible {
		t.Fatalf("failed-stat availability = %q, want %q", got, DeviceInaccessible)
	}
}

func TestRenderKMonadInputQuotesThePrivateDevicePath(t *testing.T) {
	rendered, err := (defaultSystem{}).RenderKMonadInput("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	if rendered != `input (device-file "/dev/null")` {
		t.Fatalf("unexpected rendered input: %q", rendered)
	}
}

func TestRenderKMonadDefcfgOwnsInputAndUinputOutput(t *testing.T) {
	rendered, err := (defaultSystem{}).RenderKMonadDefcfg("/dev/null", "kmonad-device-manager-test")
	if err != nil {
		t.Fatal(err)
	}
	want := "(defcfg\n  input (device-file \"/dev/null\")\n  output (uinput-sink \"kmonad-device-manager-test\")\n)"
	if rendered != want {
		t.Fatalf("unexpected rendered defcfg: %q", rendered)
	}
	if _, err := (defaultSystem{}).RenderKMonadDefcfg("/dev/null", ""); err == nil {
		t.Fatal("empty output name was accepted")
	}
}

func TestLinuxInputBackendIsInjectable(t *testing.T) {
	previous := inputBackend
	inputBackend = fixtureInputBackend{
		keyboards: []KeyboardDevice{{Identity: "fixture", DisplayName: "Fixture keyboard", Availability: DeviceConnected}},
		observer:  fixtureKeypressObserver{},
	}
	t.Cleanup(func() { inputBackend = previous })

	devices, err := (defaultSystem{}).ListKeyboards()
	if err != nil || len(devices) != 1 || devices[0].DisplayName != "Fixture keyboard" {
		t.Fatalf("fixture discovery result = %#v, %v", devices, err)
	}
	observer, err := (defaultSystem{}).KeypressObserver("fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.WaitForKeypress(context.Background()); err != nil {
		t.Fatalf("fixture observer failed: %v", err)
	}
}

func TestRealKeyboardDiscovery(t *testing.T) {
	if os.Getenv("KMONAD_TEST_REAL_INPUT") != "1" {
		t.Skip("set KMONAD_TEST_REAL_INPUT=1 to test host keyboard discovery")
	}
	previous := inputBackend
	inputBackend = sysfsInputBackend{}
	t.Cleanup(func() { inputBackend = previous })
	devices, err := (defaultSystem{}).ListKeyboards()
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) == 0 {
		t.Fatal("no keyboard-capable input interfaces discovered")
	}
	for _, device := range devices {
		if device.Identity == "" || device.NodePath == "" {
			t.Fatalf("incomplete real-device discovery result: %#v", device)
		}
	}
}

func TestContainsKeypressIgnoresKeyRepeats(t *testing.T) {
	timevalSize := int(unsafe.Sizeof(unix.Timeval{}))
	eventSize := timevalSize + 8
	data := make([]byte, eventSize*2)
	binary.NativeEndian.PutUint16(data[timevalSize:], unix.EV_KEY)
	binary.NativeEndian.PutUint32(data[timevalSize+4:], 2)
	binary.NativeEndian.PutUint16(data[eventSize+timevalSize:], unix.EV_KEY)
	binary.NativeEndian.PutUint32(data[eventSize+timevalSize+4:], 1)
	if !containsKeypress(data, timevalSize) {
		t.Fatal("keypress was not found")
	}
	binary.NativeEndian.PutUint32(data[eventSize+timevalSize+4:], 0)
	if containsKeypress(data, timevalSize) {
		t.Fatal("key release or repeat was treated as a keypress")
	}
}

func TestListKeyboardsFiltersPointerOnlyDevices(t *testing.T) {
	previousRoot := inputSysfsRoot
	inputSysfsRoot = t.TempDir()
	defer func() { inputSysfsRoot = previousRoot }()
	writeInputDevice := func(t *testing.T, event, capabilities, name string) {
		t.Helper()
		root := filepath.Join(inputSysfsRoot, event, "device")
		if err := os.MkdirAll(filepath.Join(root, "capabilities"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "capabilities", "key"), []byte(capabilities), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "name"), []byte(name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "id"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "id", "vendor"), []byte("046d\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeInputDevice(t, "event0", "1000 40000000", "Keyboard")
	writeInputDevice(t, "event1", "40000000", "Pointer")
	devices, err := (defaultSystem{}).ListKeyboards()
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].DisplayName != "Keyboard" || devices[0].Vendor != "046d" || devices[0].IdentityStability != "topology" {
		t.Fatalf("unexpected keyboard discovery result: %#v", devices)
	}
}

func TestCompositeUSBKeyboardReconnect(t *testing.T) {
	previousRoot := inputSysfsRoot
	defer func() { inputSysfsRoot = previousRoot }()
	inputSysfsRoot = t.TempDir()
	parent := filepath.Join(t.TempDir(), "1-2")
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(parent, "serial"), "20250901")
	discover := func(instance string) []KeyboardDevice {
		t.Helper()
		for _, number := range []string{"00", "02"} {
			iface := filepath.Join(parent, "1-2:1."+number)
			write(filepath.Join(iface, "bInterfaceNumber"), number)
			node := filepath.Join(iface, "hid."+instance, "input", "input"+instance)
			write(filepath.Join(node, "id/vendor"), "36b0")
			write(filepath.Join(node, "id/product"), "30e7")
			write(filepath.Join(node, "capabilities/key"), "1000 40000000")
			write(filepath.Join(node, "name"), "Smurve80")
			event := filepath.Join(inputSysfsRoot, "event"+number+instance)
			if err := os.Mkdir(event, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(node, filepath.Join(event, "device")); err != nil {
				t.Fatal(err)
			}
		}
		devices, err := (defaultSystem{}).ListKeyboards()
		if err != nil || len(devices) != 2 || devices[0].Identity == devices[1].Identity {
			t.Fatalf("expected two distinct interfaces: %v, %v", devices, err)
		}
		return devices
	}
	before := discover("97")
	inputSysfsRoot = t.TempDir()
	after := discover("102")
	for i := range before {
		if before[i].Identity != after[i].Identity || after[i].Serial != "20250901" {
			t.Fatalf("reconnect changed identity or lost serial: %+v -> %+v", before[i], after[i])
		}
	}
}

func TestProcessMatchesEnvShebang(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kmonad-test")
	if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\nwhile true; do sleep 1; done\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "snapshot.kbd")
	command := exec.Command(path, config)
	(defaultSystem{}).ConfigureChild(command)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = (defaultSystem{}).SignalProcess(command.Process.Pid, SignalKill)
		_ = command.Wait()
	})
	deadline := time.Now().Add(time.Second)
	for !(defaultSystem{}).ProcessMatchesCommand(command.Process.Pid, path, config) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !(defaultSystem{}).ProcessMatchesCommand(command.Process.Pid, path, config) {
		arguments, _ := processArguments(command.Process.Pid)
		executable, _ := os.Readlink(procPath(command.Process.Pid, "exe"))
		t.Fatalf("env-shebang process was not matched: arguments=%q executable=%q", arguments, executable)
	}
	if (defaultSystem{}).ProcessMatchesCommand(command.Process.Pid, path, config+"-other") {
		t.Fatal("process matched a different configuration snapshot")
	}
}

func TestStartKMonadMapsMissingCommand(t *testing.T) {
	_, err := (defaultSystem{}).StartKMonad(filepath.Join(t.TempDir(), "missing-kmonad"), nil, nil, nil)
	if !errors.Is(err, ErrCommandNotFound) {
		t.Fatalf("StartKMonad(missing command) error = %v, want ErrCommandNotFound", err)
	}
}

func TestKeyCapabilitiesDelegatesToInputBackend(t *testing.T) {
	previous := inputBackend
	inputBackend = fixtureInputBackend{capabilities: []KeyCode{KeyEsc, KeyA, Key102ND}}
	t.Cleanup(func() { inputBackend = previous })
	codes, err := (defaultSystem{}).KeyCapabilities("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	want := []KeyCode{KeyEsc, KeyA, Key102ND}
	if len(codes) != len(want) {
		t.Fatalf("KeyCapabilities = %v, want %v", codes, want)
	}
	for index := range want {
		if codes[index] != want[index] {
			t.Fatalf("KeyCapabilities = %v, want %v", codes, want)
		}
	}
}

func TestKeyCodesFromBitfieldExpandsWords(t *testing.T) {
	bitsPerWord := int(unsafe.Sizeof(uintptr(0))) * 8
	words := make([]uintptr, (keyEventCodeMax+1+bitsPerWord-1)/bitsPerWord)
	set := func(code int) { words[code/bitsPerWord] |= uintptr(1) << uint(code%bitsPerWord) }
	set(1)  // KeyEsc
	set(30) // KeyA
	set(86) // Key102ND
	codes := keyCodesFromBitfield(words)
	want := []KeyCode{KeyEsc, KeyA, Key102ND}
	if len(codes) != len(want) {
		t.Fatalf("keyCodesFromBitfield = %v, want %v", codes, want)
	}
	for index := range want {
		if codes[index] != want[index] {
			t.Fatalf("keyCodesFromBitfield = %v, want %v", codes, want)
		}
	}
}

func TestContainsKeyCodeMatchesOnlyRequestedCode(t *testing.T) {
	timevalSize := int(unsafe.Sizeof(unix.Timeval{}))
	eventSize := timevalSize + 8
	event := make([]byte, eventSize)
	binary.NativeEndian.PutUint16(event[timevalSize:], unix.EV_KEY)
	binary.NativeEndian.PutUint16(event[timevalSize+2:], uint16(KeyA))
	binary.NativeEndian.PutUint32(event[timevalSize+4:], 1)
	if !containsKeyCode(event, timevalSize, KeyA) {
		t.Fatal("matching key code was not detected")
	}
	if containsKeyCode(event, timevalSize, KeyB) {
		t.Fatal("unrelated key code was matched")
	}
	if !containsKeypress(event, timevalSize) {
		t.Fatal("keypress was not detected by the generic matcher")
	}
	// A key release must not satisfy either matcher.
	binary.NativeEndian.PutUint32(event[timevalSize+4:], 0)
	if containsKeyCode(event, timevalSize, KeyA) || containsKeypress(event, timevalSize) {
		t.Fatal("a key release was treated as a keypress")
	}
	// A non-key event must not satisfy either matcher.
	binary.NativeEndian.PutUint16(event[timevalSize:], unix.EV_REL)
	binary.NativeEndian.PutUint32(event[timevalSize+4:], 1)
	if containsKeyCode(event, timevalSize, KeyA) || containsKeypress(event, timevalSize) {
		t.Fatal("a non-key event was treated as a keypress")
	}
}

func TestAttachProcessCgroupWritesLimitsAndPID(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "keyboard.kbd")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"memory.max", "cpu.max", "cgroup.procs"} {
		if err := os.WriteFile(filepath.Join(child, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KMONAD_CGROUP_ROOT", root)
	t.Setenv("KMONAD_PROCESS_MEMORY_MAX", "64M")
	t.Setenv("KMONAD_PROCESS_CPU_MAX", "50000 100000")
	if _, err := Default().ResourcePolicy()("keyboard.kbd", 1234); err != nil {
		t.Fatal(err)
	}
	for name, expected := range map[string]string{"memory.max": "64M\n", "cpu.max": "50000 100000\n", "cgroup.procs": "1234\n"} {
		data, err := os.ReadFile(filepath.Join(child, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != expected {
			t.Fatalf("%s: expected %q, got %q", name, expected, data)
		}
	}
}

func TestAttachProcessCgroupCleansPartialSetup(t *testing.T) {
	root := t.TempDir()
	t.Setenv("KMONAD_CGROUP_ROOT", root)
	t.Setenv("KMONAD_PROCESS_MEMORY_MAX", "64M")
	path := filepath.Join(root, "keyboard.kbd")
	if _, err := Default().ResourcePolicy()("keyboard.kbd", 1234); err == nil {
		t.Fatal("partial cgroup setup unexpectedly succeeded")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("partial cgroup was not removed: %v", err)
	}
}

func TestCleanupCgroupRefusesNonemptyCgroup(t *testing.T) {
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "cgroup.procs"), []byte("1234\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (defaultSystem{}).cleanupCgroup(path); err == nil {
		t.Fatal("nonempty cgroup was removed")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("nonempty cgroup disappeared: %v", err)
	}
}

func TestPidfdSignalTracksTheStartedProcess(t *testing.T) {
	host := defaultSystem{}
	cmd := exec.Command("sleep", "10")
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	processInfo := host.StartedProcess(cmd.Process.Pid)
	if processInfo.Handle == nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Skip("pidfds are unavailable on this kernel")
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = processInfo.Handle.Close()
	})
	if err := host.SignalProcessHandle(processInfo.Handle, SignalTerminate); err != nil {
		t.Fatalf("pidfd signal failed: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		if !strings.Contains(err.Error(), "signal: terminated") {
			t.Fatalf("unexpected process exit: %v", err)
		}
	}
}

func TestEngineGrabConflict(t *testing.T) {
	for _, tc := range []struct {
		message string
		busy    bool
	}{
		{"kmonad: /dev/input/event9: Could not perform IOCTL grab: resource busy (Device or resource busy)", true},
		{"Could not perform IOCTL grab: permission denied", false},
		{"output: resource busy", false},
	} {
		diagnostic := &grabDiagnostic{}
		cmd := exec.Command("sh", "-c", `echo "$1" >&2; exit 1`, "test", tc.message)
		cmd.Stderr = diagnostic
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		err := (linuxChildProcess{command: cmd, capture: diagnostic}).Wait()
		if err == nil || strings.Contains(err.Error(), "keyboard busy") != tc.busy || strings.Contains(err.Error(), "/dev/") {
			t.Fatalf("%q: %v", tc.message, err)
		}
	}
}
