package manager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func fakeKMonad(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kmonad-test")
	script := `#!/bin/sh
if [ "${1:-}" = --dry-run ]; then
  case "$(basename "$2")" in
	    *invalid.kbd*) exit 1 ;;
  esac
  exit 0
fi
if [ "${1:-}" = --version ]; then
  printf '%s\n' 'KMonad 0.4.1'
  exit 0
fi
case "$(basename "$1")" in
	  *crash.kbd*) exit 1 ;;
esac
trap 'exit 0' TERM INT
while :; do sleep 0.01; done
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

type testChildProcess struct{ command *exec.Cmd }

func (process testChildProcess) PID() int    { return process.command.Process.Pid }
func (process testChildProcess) Wait() error { return process.command.Wait() }

type unsupportedTestSystem struct{ platform.System }

func (unsupportedTestSystem) Supported() bool             { return false }
func (unsupportedTestSystem) Features() platform.Features { return platform.Features{} }

type outputUnavailableTestSystem struct{ platform.System }

func (outputUnavailableTestSystem) RenderKMonadDefcfg(string, string) (string, error) {
	return "", platform.ErrKMonadOutputUnavailable
}

func useUnsupportedPlatform(t *testing.T) {
	t.Helper()
	previous := host
	host = unsupportedTestSystem{System: previous}
	t.Cleanup(func() { host = previous })
}

func useUnavailableOutputPlatform(t *testing.T) {
	t.Helper()
	previous := host
	host = outputUnavailableTestSystem{System: previous}
	t.Cleanup(func() { host = previous })
}

func writeKBD(t *testing.T, path, device string) {
	t.Helper()
	content := "(defcfg\n  input (device-file \"" + device + "\")\n)\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func testManager(t *testing.T, configDir, command string) *manager {
	t.Helper()
	m := &manager{
		configDir:      configDir,
		kmonadCommand:  command,
		stopTimeout:    100 * time.Millisecond,
		dryRunTimeout:  100 * time.Millisecond,
		maxConfigs:     128,
		maxConfigBytes: defaultMaxConfigBytes,
		states:         make(map[string]*configState),
		duplicates:     make(map[string]string),
		commands:       make(chan managerCommand, managerCommandQueueSize),
	}
	t.Cleanup(m.cleanup)
	return m
}

func TestManagerCommandsRunOnlyThroughTheOwnerLoop(t *testing.T) {
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.run(ctx, time.Hour)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("manager owner loop did not stop")
		}
	})
	var executed atomic.Bool
	result := m.submitCommand(context.Background(), func(_ context.Context, owner *manager) commandResult {
		executed.Store(owner == m)
		return commandResult{result: "executed"}
	})
	if result.err != nil || result.result != "executed" || !executed.Load() {
		t.Fatalf("command did not execute through owner: %#v", result)
	}
}

func TestManagerCommandQueueIsBounded(t *testing.T) {
	m := &manager{commands: make(chan managerCommand, 1)}
	first := managerCommand{ctx: context.Background(), execute: func(context.Context, *manager) commandResult { return commandResult{} }, reply: make(chan commandResult, 1)}
	m.commands <- first
	result := m.submitCommand(context.Background(), func(context.Context, *manager) commandResult { return commandResult{} })
	if result.err == nil || result.err.Code != "resource_exhausted" {
		t.Fatalf("full command queue returned %#v", result)
	}
	m.executeCommand(<-m.commands)
	if result := <-first.reply; result.err != nil {
		t.Fatalf("queued command failed: %#v", result)
	}
}

func TestExpiredManagerCommandIsNotQueued(t *testing.T) {
	m := &manager{commands: make(chan managerCommand, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	result := m.submitCommand(ctx, func(context.Context, *manager) commandResult {
		called = true
		return commandResult{}
	})
	if result.err == nil || result.err.Code != "deadline_exceeded" || called || len(m.commands) != 0 {
		t.Fatalf("expired command was not rejected before enqueue: %#v", result)
	}
}

func TestDeviceRegistryRetainsDisconnectedDeviceAcrossReload(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	identity := "serial:046d:c31c:ABC123"
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		return []platform.KeyboardDevice{{Identity: identity, FallbackIdentity: "topology:test", IdentityStability: "serial", DisplayName: "Keyboard"}}, nil
	}
	path := filepath.Join(t.TempDir(), "devices.json")
	m := &manager{devices: make(map[string]Device), deviceRegistryPath: path}
	m.refreshDevices()
	if len(m.deviceList()) != 1 {
		t.Fatalf("connected keyboard was not retained")
	}
	first, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	m.refreshDevices()
	if next, err := os.Stat(path); err != nil || !os.SameFile(first, next) {
		t.Fatalf("unchanged registry was replaced: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	m.refreshDevices()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("missing registry was not restored: %v", err)
	}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	m.refreshDevices()
	device := m.deviceList()[0]
	if device.Availability != DeviceDisconnected || device.ReasonCode != ReasonDeviceDisconnected {
		t.Fatalf("unexpected disconnected device: %#v", device)
	}
	restarted := &manager{devices: make(map[string]Device), deviceRegistryPath: path}
	restarted.loadDeviceRegistry()
	if got := restarted.deviceList(); len(got) != 1 || got[0].ID != device.ID || got[0].Availability != DeviceDisconnected {
		t.Fatalf("registry did not survive reload: %#v", got)
	}
}

func TestExternalOutputInventory(t *testing.T) {
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	data := `(defcfg input (device-file "/dev/null")
	;; output (uinput-sink "Other")
	#| output (uinput-sink "Other") |#
	output (uinput-sink "Thinkpad"))`
	if err := os.WriteFile(filepath.Join(m.configDir, "thinkpad.kbd"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	output := platform.KeyboardDevice{Identity: "new", IdentityStability: "topology", NodePath: "/dev/zero",
		DisplayName: "Thinkpad", Vendor: "1235", Product: "5679", Virtual: true, Availability: platform.DeviceConnected}
	physical := platform.KeyboardDevice{Identity: "physical", DisplayName: "Thinkpad", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	other := output
	other.Identity, other.DisplayName, other.NodePath = "other", "Other", "/dev/full"
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		return []platform.KeyboardDevice{physical, output, other}, nil
	}
	m.devices = map[string]Device{
		"old":       {ID: "old", DisplayName: "Thinkpad", Vendor: "1235", Product: "5679", IdentityStability: IdentityTopology, Role: DeviceRoleInput},
		"unplugged": {ID: "unplugged", DisplayName: "Thinkpad", Vendor: "0001", Product: "0001", Role: DeviceRoleInput},
	}
	m.refreshDevices()
	for id, want := range map[string]DeviceRole{
		opaqueDeviceID("new"): DeviceRoleManagerOutput, "old": DeviceRoleManagerOutput,
		opaqueDeviceID("physical"): DeviceRoleInput, opaqueDeviceID("other"): DeviceRoleInput, "unplugged": DeviceRoleInput,
	} {
		if got := m.devices[id].Role; got != want {
			t.Errorf("%s role = %s, want %s", id, got, want)
		}
	}
}

func TestManagerOutputsAreClassifiedAndCannotBeConfigured(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	physical := platform.KeyboardDevice{
		Identity: "serial:physical", IdentityStability: "serial", NodePath: "/dev/null",
		Availability: platform.DeviceConnected,
	}
	physicalID := opaqueDeviceID(physical.Identity)
	outputName := managedOutputName(physicalID)
	// A physical keyboard with the exact generated name is still an input. The
	// companion virtual device is the only record the manager must hide.
	physical.DisplayName = outputName
	output := platform.KeyboardDevice{
		Identity: "topology:manager-output", IdentityStability: "topology", NodePath: "/dev/zero",
		Availability: platform.DeviceConnected, DisplayName: outputName, Virtual: true,
	}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{physical, output}, nil }
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	m.managedConfigDir = t.TempDir()
	m.managedConfigs = map[string]managedConfiguration{
		"cfg_00000000000000000000000000000000": {
			Version: managedConfigurationStoreVersion, Ownership: ConfigurationManaged,
			ID: "cfg_00000000000000000000000000000000", Name: "Output", Revision: 1,
			Model: ManagedConfigurationModel{DeviceID: physicalID},
		},
		"cfg_00000000000000000000000000000001": {
			Version: managedConfigurationStoreVersion, Ownership: ConfigurationManaged,
			ID: "cfg_00000000000000000000000000000001", Name: "Invalid output target", Revision: 1,
			Model: ManagedConfigurationModel{DeviceID: opaqueDeviceID("topology:manager-output")},
		},
	}

	snapshot := m.snapshot()
	roles := make(map[string]DeviceRole, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		roles[device.ID] = device.Role
	}
	if roles[physicalID] != DeviceRoleInput || roles[opaqueDeviceID(output.Identity)] != DeviceRoleManagerOutput {
		t.Fatalf("snapshot device roles = %#v", roles)
	}

	outputID := opaqueDeviceID(output.Identity)
	if _, validation := m.renderManagedConfiguration(ManagedConfigurationModel{DeviceID: outputID, Behavior: "(defsrc a)"}); validation.ReasonCode != ReasonDeviceManagerOutput {
		t.Fatalf("manager output render result = %#v", validation)
	}
	content := `(defcfg input (device-file "/dev/zero"))`
	preview := m.prepareValidationPreview(context.Background(), validationPreviewParams{Content: &content})
	validation, ok := preview.result.(ValidationResult)
	if preview.err != nil || !ok || validation.ReasonCode != ReasonDeviceManagerOutput {
		t.Fatalf("manager output preview = %#v", preview)
	}
	applied := m.prepareManagedApply(context.Background(), configurationApplyParams{
		Name: "Output", Model: ManagedConfigurationModel{DeviceID: outputID, Behavior: "(defsrc a)"},
	})
	if operation := operationFromCommandResult(t, applied); operation.ReasonCode != ReasonDeviceManagerOutput {
		t.Fatalf("manager output apply = %#v", operation)
	}
	identified := m.startIdentification(context.Background(), identifyStartParams{DeviceID: outputID})
	if identified.err == nil || identified.err.Code != "device_not_configurable" {
		t.Fatalf("manager output identification = %#v", identified)
	}
	lifecycle := m.setManagedConfigurationEnabled(context.Background(), configurationSetEnabledParams{
		ConfigurationID: "cfg_00000000000000000000000000000001", ExpectedRevision: 1, Enabled: true,
	})
	if lifecycle.err == nil || lifecycle.err.Code != "device_not_configurable" {
		t.Fatalf("manager output lifecycle = %#v", lifecycle)
	}

	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{physical}, nil }
	m.refreshDevices()
	if device := m.devices[outputID]; device.Role != DeviceRoleManagerOutput || device.Availability != DeviceDisconnected {
		t.Fatalf("retained output = %#v", device)
	}
}

func TestDeviceRegistryMigratesDisconnectedManagerOutputRole(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	inputID := opaqueDeviceID("serial:physical")
	path := filepath.Join(t.TempDir(), "devices.json")
	// Deliberately omit role to reproduce a registry written before the field
	// existed, rather than serializing Device with its empty role value.
	data, err := json.Marshal(map[string]any{"devices": []map[string]string{{
		"id": "dev_retained_output", "display_name": managedOutputName(inputID), "availability": string(DeviceDisconnected),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &manager{
		devices:            make(map[string]Device),
		deviceRegistryPath: path,
		managedConfigs: map[string]managedConfiguration{
			"cfg_output": {Model: ManagedConfigurationModel{DeviceID: inputID}},
		},
	}
	m.loadDeviceRegistry()
	m.refreshDevices()
	if device := m.devices["dev_retained_output"]; device.Role != DeviceRoleManagerOutput || device.Availability != DeviceDisconnected {
		t.Fatalf("migrated output = %#v", device)
	}
	persisted, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(persisted), `"role":"manager_output"`) {
		t.Fatalf("corrected registry was not persisted: %q, %v", persisted, err)
	}
}

func TestDiscoverDevicesReportsPlatformAvailability(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		return []platform.KeyboardDevice{{
			Identity: "topology:test", IdentityStability: "topology", DisplayName: "Keyboard",
			Availability: platform.DeviceInaccessible,
		}}, nil
	}
	devices, err := discoverDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Availability != DeviceInaccessible || devices[0].ReasonCode != ReasonDeviceInaccessible {
		t.Fatalf("unexpected discovered device: %#v", devices)
	}
}

func TestDeviceRegistryReportsConflictingClaims(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	configDir := t.TempDir()
	writeKBD(t, filepath.Join(configDir, "one.kbd"), "/dev/null")
	writeKBD(t, filepath.Join(configDir, "two.kbd"), "/dev/null")
	scans := 0
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		scans++
		return []platform.KeyboardDevice{{
			Identity: "topology:test", IdentityStability: "topology", DisplayName: "Keyboard",
			NodePath: "/dev/null", Availability: platform.DeviceConnected,
		}}, nil
	}
	m := testManager(t, configDir, fakeKMonad(t))
	m.refreshInventory()
	if scans != 1 || len(m.externalConfigs) != 2 {
		t.Fatalf("got %d scans for %d configurations", scans, len(m.externalConfigs))
	}
	for _, configuration := range m.externalConfigs {
		if configuration.DeviceID != opaqueDeviceID("topology:test") {
			t.Fatalf("incorrect device association: %#v", configuration)
		}
	}
	devices := m.deviceList()
	if len(devices) != 1 || devices[0].Availability != DeviceConflicting || devices[0].ReasonCode != ReasonDeviceConflicting || !devices[0].RuntimeConflict {
		t.Fatalf("unexpected conflicting device: %#v", devices)
	}
	if got, want := devices[0].ConfiguredBy, []string{"one.kbd", "two.kbd"}; !slices.Equal(got, want) {
		t.Fatalf("configured-by = %q, want %q", got, want)
	}
}

func TestStatusReportsUnsupportedConfiguredDevice(t *testing.T) {
	configDir := t.TempDir()
	input := filepath.Join(t.TempDir(), "not-a-device")
	if err := os.WriteFile(input, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writeKBD(t, filepath.Join(configDir, "keyboard.kbd"), input)
	m := testManager(t, configDir, fakeKMonad(t))
	m.statusPath = filepath.Join(t.TempDir(), "status.json")
	m.writeStatus()
	status := readStatusFile(m.statusPath)
	if status == nil || len(status.Configurations) != 1 {
		t.Fatalf("missing status: %#v", status)
	}
	config := status.Configurations[0]
	if config.Connected || config.Availability != DeviceUnsupported || config.AvailabilityReasonCode != ReasonDeviceUnsupported || config.ReasonCode != ReasonDeviceUnsupported {
		t.Fatalf("unexpected configured-device status: %#v", config)
	}
}

func TestIdentificationPausesOnlyTheSelectedConfiguration(t *testing.T) {
	configDir := t.TempDir()
	selected := filepath.Join(configDir, "selected.kbd")
	unrelated := filepath.Join(configDir, "unrelated.kbd")
	writeKBD(t, selected, "/dev/null")
	writeKBD(t, unrelated, "/dev/zero")
	m := testManager(t, configDir, fakeKMonad(t))
	m.identification = &identificationSession{platformID: deviceIdentityForTest(t, "/dev/null")}
	m.reconcile(time.Now())
	if m.states[selected] != nil {
		t.Fatal("selected configuration started during identification")
	}
	if state := m.states[unrelated]; state == nil || state.process == nil {
		t.Fatalf("unrelated configuration did not keep running: %#v", state)
	}
	m.identification = nil
	m.reconcile(time.Now())
	if state := m.states[selected]; state == nil || state.process == nil {
		t.Fatalf("selected configuration was not restored: %#v", state)
	}
}

func TestRenderManagedConfigurationOwnsInputAndOutputTargets(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	keyboard := platform.KeyboardDevice{
		Identity: "topology:render", IdentityStability: "topology", NodePath: "/dev/null",
		Availability: platform.DeviceConnected, DisplayName: "Keyboard",
	}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	m := &manager{devices: make(map[string]Device)}
	content, result := m.renderManagedConfiguration(ManagedConfigurationModel{
		DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)\n(deflayer base a)",
	})
	if result.Outcome != ValidationValid {
		t.Fatalf("unexpected render result: %#v", result)
	}
	want := "(defcfg\n  input (device-file \"/dev/null\")\n  output (uinput-sink \"" + managedOutputName(opaqueDeviceID(keyboard.Identity)) + "\")\n)\n(defsrc a)\n(deflayer base a)\n"
	if string(content) != want {
		t.Fatalf("rendered content = %q, want %q", content, want)
	}

	for _, behavior := range []string{
		"(defcfg input (device-file \"/dev/wrong\"))",
		"(device-file \"/dev/wrong\")",
		"(uinput-sink \"caller-output\")",
	} {
		_, result = m.renderManagedConfiguration(ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: behavior})
		if result.Outcome != ValidationRejected || result.ReasonCode != ReasonCandidateUnsupported {
			t.Fatalf("manager-owned configuration %q was accepted: %#v", behavior, result)
		}
	}
}

func TestRenderManagedConfigurationBlocksStaleAndAmbiguousDevices(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	staleID := opaqueDeviceID("topology:stale")
	m := &manager{devices: map[string]Device{staleID: {ID: staleID, Availability: DeviceConnected}}}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	_, result := m.renderManagedConfiguration(ManagedConfigurationModel{DeviceID: staleID})
	if result.Outcome != ValidationBlocked || result.ReasonCode != ReasonDeviceDisconnected {
		t.Fatalf("stale device was not blocked: %#v", result)
	}

	first := platform.KeyboardDevice{Identity: "serial:duplicate", FallbackIdentity: "topology:duplicate", IdentityStability: "serial", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	second := first
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{first, second}, nil }
	ambiguousID := opaqueDeviceID(first.FallbackIdentity)
	_, result = m.renderManagedConfiguration(ManagedConfigurationModel{DeviceID: ambiguousID})
	if result.Outcome != ValidationBlocked || result.ReasonCode != ReasonDeviceIdentityAmbiguous {
		t.Fatalf("ambiguous device was not blocked: %#v", result)
	}
}

func TestValidationPreviewUsesRuntimeSnapshotAndDetectsConflicts(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	keyboard := platform.KeyboardDevice{Identity: "topology:validation", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	result := m.prepareValidationPreview(context.Background(), validationPreviewParams{Model: &ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)"}})
	preparation, ok := result.result.(validationPreparation)
	if result.err != nil || !ok {
		t.Fatalf("validation was not prepared: %#v", result)
	}
	if filepath.Dir(preparation.snapshotPath) != filepath.Join(runtime, "kmonad-device-manager-snapshots") {
		t.Fatalf("validation snapshot escaped runtime directory: %q", preparation.snapshotPath)
	}
	if validation := runPreparedValidation(context.Background(), preparation); validation.Outcome != ValidationValid {
		t.Fatalf("prepared validation failed: %#v", validation)
	}
	if _, err := os.Stat(preparation.snapshotPath); !os.IsNotExist(err) {
		t.Fatalf("validation snapshot was not removed: %v", err)
	}

	configDir := t.TempDir()
	writeKBD(t, filepath.Join(configDir, "claimed.kbd"), "/dev/null")
	m = testManager(t, configDir, fakeKMonad(t))
	content := "(defcfg input (device-file \"/dev/null\"))"
	result = m.prepareValidationPreview(context.Background(), validationPreviewParams{Content: &content})
	validation, ok := result.result.(ValidationResult)
	if result.err != nil || !ok || validation.Outcome != ValidationBlocked || validation.ReasonCode != ReasonDeviceConflicting || len(validation.Diagnostics) != 1 || validation.Diagnostics[0].Location != nil {
		t.Fatalf("claimed device was not blocked: %#v", result)
	}
}

func TestValidationPreviewBehaviorOnlyModelPassesCompleteManagerRendering(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	keyboard := platform.KeyboardDevice{Identity: "topology:complete-preview", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	validator := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then
  grep -q 'input (device-file "/dev/null")' "$2" || exit 1
  grep -q 'output (uinput-sink "kmonad-device-manager-' "$2" || exit 1
  grep -q '(defsrc caps)' "$2" || exit 1
  grep -q '(deflayer base esc)' "$2" || exit 1
  exit 0
fi
exit 1`)
	m := testManager(t, t.TempDir(), validator)
	prepared := m.prepareValidationPreview(context.Background(), validationPreviewParams{Model: &ManagedConfigurationModel{
		DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc caps)\n(deflayer base esc)",
	}})
	preparation, ok := prepared.result.(validationPreparation)
	if prepared.err != nil || !ok {
		t.Fatalf("behavior-only preview was not prepared: %#v", prepared)
	}
	if validation := runPreparedValidation(context.Background(), preparation); validation.Outcome != ValidationValid {
		t.Fatalf("behavior-only preview did not validate: %#v", validation)
	}
}

func TestValidationPreviewMapsExactSubmittedBehaviorDiagnostic(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	keyboard := platform.KeyboardDevice{Identity: "topology:mapped-preview", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	behavior := "(defsrc a)\n(deflayer base (bad-action a))"
	validator := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then
  printf '%s\n' 'parse error at line 6, column 17' >&2
  exit 1
fi
exit 1`)
	m := testManager(t, t.TempDir(), validator)
	prepared := m.prepareValidationPreview(context.Background(), validationPreviewParams{Model: &ManagedConfigurationModel{
		DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: behavior,
	}})
	preparation, ok := prepared.result.(validationPreparation)
	if prepared.err != nil || !ok {
		t.Fatalf("mapped preview was not prepared: %#v", prepared)
	}
	validation := runPreparedValidation(context.Background(), preparation)
	if validation.Outcome != ValidationRejected || len(validation.Diagnostics) != 1 {
		t.Fatalf("mapped preview result = %#v", validation)
	}
	digest := sha256.Sum256([]byte(behavior))
	if got, want := validation.CandidateDigest, "sha256:"+fmt.Sprintf("%x", digest); got != want {
		t.Fatalf("candidate digest = %q, want %q", got, want)
	}
	wantLocation := &DiagnosticLocation{Scope: submittedBehaviorScope, StartLine: 2, StartColumn: 17, EndLine: 2, EndColumn: 18}
	if got := validation.Diagnostics[0].Location; !reflect.DeepEqual(got, wantLocation) {
		t.Fatalf("location = %#v, want %#v", got, wantLocation)
	}
	if len(m.states) != 0 {
		t.Fatalf("preview started a mapping: %#v", m.states)
	}
	if entries, err := os.ReadDir(m.configDir); err != nil || len(entries) != 0 {
		t.Fatalf("preview persisted a configuration: entries=%#v, err=%v", entries, err)
	}
}

func TestValidationPreviewOmitsWrapperAndAmbiguousLocations(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	keyboard := platform.KeyboardDevice{Identity: "topology:unmapped-preview", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	for name, diagnostic := range map[string]string{
		"wrapper":     "parse error at line 2, column 3",
		"ambiguous":   "parse error at 6:16-6:19",
		"whole_layer": "parse error at 6:1-6:20",
	} {
		t.Run(name, func(t *testing.T) {
			validator := scriptCommand(t, "if [ \"${1:-}\" = --dry-run ]; then\n  printf '%s\\n' '"+diagnostic+"' >&2\n  exit 1\nfi\nexit 1")
			m := testManager(t, t.TempDir(), validator)
			prepared := m.prepareValidationPreview(context.Background(), validationPreviewParams{Model: &ManagedConfigurationModel{
				DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)\n(deflayer base a b)",
			}})
			preparation, ok := prepared.result.(validationPreparation)
			if prepared.err != nil || !ok {
				t.Fatalf("unmapped preview was not prepared: %#v", prepared)
			}
			validation := runPreparedValidation(context.Background(), preparation)
			if validation.Outcome != ValidationRejected || validation.Diagnostics[0].Location != nil {
				t.Fatalf("unmapped preview result = %#v", validation)
			}
		})
	}
}

func TestValidationPreviewBlockedResultsNeverHaveLocations(t *testing.T) {
	for name, command := range map[string]string{
		"dependency": "/definitely/not/a/kmonad",
		"timeout":    scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then sleep 10; fi`),
	} {
		t.Run(name, func(t *testing.T) {
			m := testManager(t, t.TempDir(), command)
			m.dryRunTimeout = 10 * time.Millisecond
			content := "(defcfg input (device-file \"/dev/null\"))"
			prepared := m.prepareValidationPreview(context.Background(), validationPreviewParams{Content: &content})
			preparation, ok := prepared.result.(validationPreparation)
			if prepared.err != nil || !ok {
				t.Fatalf("blocked preview was not prepared: %#v", prepared)
			}
			validation := runPreparedValidation(context.Background(), preparation)
			if validation.Outcome != ValidationBlocked || validation.Diagnostics[0].Location != nil {
				t.Fatalf("blocked preview result = %#v", validation)
			}
		})
	}
}

func TestValidationPreviewDeviceBlocksHaveNoAssignmentLocation(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	for name, availability := range map[string]platform.DeviceAvailability{
		"disconnected": platform.DeviceDisconnected,
		"inaccessible": platform.DeviceInaccessible,
	} {
		t.Run(name, func(t *testing.T) {
			keyboard := platform.KeyboardDevice{Identity: "topology:" + name, IdentityStability: "topology", NodePath: "/dev/null", Availability: availability}
			listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
			m := testManager(t, t.TempDir(), fakeKMonad(t))
			result := m.prepareValidationPreview(context.Background(), validationPreviewParams{Model: &ManagedConfigurationModel{
				DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(deflayer base a)",
			}})
			validation, ok := result.result.(ValidationResult)
			if result.err != nil || !ok || validation.Outcome != ValidationBlocked || len(validation.Diagnostics) != 1 || validation.Diagnostics[0].Location != nil {
				t.Fatalf("device block result = %#v", result)
			}
		})
	}
}

func TestSubmittedBehaviorDigestAndLocationsAreForwardCompatible(t *testing.T) {
	if submittedBehaviorDigest("a") != submittedBehaviorDigest("a") || submittedBehaviorDigest("a") == submittedBehaviorDigest("A") {
		t.Fatal("submitted behavior digest is not stable over exact bytes")
	}
	var diagnostic Diagnostic
	if err := json.Unmarshal([]byte(`{"id":"future","severity":"error","reason_code":"validation_failed","summary":"x","remediation":"x","location":{"scope":"future_scope","start_line":1,"start_column":1,"end_line":1,"end_column":2}}`), &diagnostic); err != nil {
		t.Fatal(err)
	}
	if diagnostic.Location == nil || diagnostic.Location.Scope != "future_scope" {
		t.Fatalf("future location scope did not round-trip: %#v", diagnostic)
	}
	encoded, err := json.Marshal(diagnostic)
	if err != nil {
		t.Fatal(err)
	}
	var roundTripped Diagnostic
	if err := json.Unmarshal(encoded, &roundTripped); err != nil || roundTripped.Location == nil || roundTripped.Location.Scope != "future_scope" {
		t.Fatalf("future location scope was not preserved: %#v, %v", roundTripped, err)
	}
	if noLocation := (Diagnostic{}).Location; noLocation != nil {
		t.Fatalf("absent location = %#v", noLocation)
	}
}

func TestValidationPreviewLocationFixtureBindsResponsesToSubmittedBehavior(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "validation-preview-locations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	requests := make(map[string]ManagedConfigurationModel)
	responses := make(map[string]ValidationResult)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var record struct {
			Type   string `json:"type"`
			ID     string `json:"id"`
			Params struct {
				Model *ManagedConfigurationModel `json:"model"`
			} `json:"params"`
			Result struct {
				Validation ValidationResult `json:"validation"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("invalid fixture line %q: %v", line, err)
		}
		switch record.Type {
		case "request":
			if record.Params.Model == nil {
				t.Fatalf("fixture request %q has no model", record.ID)
			}
			requests[record.ID] = *record.Params.Model
		case "response":
			responses[record.ID] = record.Result.Validation
		default:
			t.Fatalf("fixture has unknown record type %q", record.Type)
		}
	}
	if len(requests) != 3 || len(responses) != 3 {
		t.Fatalf("fixture records = %d requests, %d responses", len(requests), len(responses))
	}
	for id, request := range requests {
		response, found := responses[id]
		if !found || response.CandidateDigest != submittedBehaviorDigest(request.Behavior) {
			t.Fatalf("fixture response %q is not bound to its behavior: %#v", id, response)
		}
		for _, diagnostic := range response.Diagnostics {
			if response.Outcome == ValidationBlocked && diagnostic.Location != nil {
				t.Fatalf("blocked fixture response %q has a location", id)
			}
		}
	}
	if location := responses["mapped-rejection"].Diagnostics[0].Location; location == nil || location.Scope != submittedBehaviorScope {
		t.Fatalf("mapped fixture location = %#v", location)
	}
	if location := responses["unmapped-rejection"].Diagnostics[0].Location; location != nil {
		t.Fatalf("unmapped fixture location = %#v", location)
	}
}

func TestValidationPreviewBlocksWhenPlatformCannotRenderOutput(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	useUnavailableOutputPlatform(t)
	keyboard := platform.KeyboardDevice{Identity: "topology:unavailable-output", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	result := m.prepareValidationPreview(context.Background(), validationPreviewParams{Model: &ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc caps)"}})
	validation, ok := result.result.(ValidationResult)
	if result.err != nil || !ok || validation.Outcome != ValidationBlocked || validation.ReasonCode != ReasonPlatformUnsupported {
		t.Fatalf("unavailable platform output was not blocked: %#v", result)
	}
}

func TestValidationPreviewRejectsOversizedCandidate(t *testing.T) {
	m := &manager{maxConfigBytes: 4}
	content := "oversized"
	result := m.prepareValidationPreview(context.Background(), validationPreviewParams{Content: &content})
	validation, ok := result.result.(ValidationResult)
	if result.err != nil || !ok || validation.Outcome != ValidationRejected || validation.ReasonCode != ReasonConfigurationTooLarge {
		t.Fatalf("oversized candidate result = %#v", result)
	}
}

func TestManagedApplyPersistsImmutableRevisionAndConfirmsActivation(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	keyboard := platform.KeyboardDevice{Identity: "topology:managed-apply", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	engine := filepath.Join(t.TempDir(), "controlled")
	if err := os.WriteFile(engine, []byte(`#!/bin/sh
if [ "$1" = --dry-run ]; then exit 0; fi
while read -r cmd; do
 test "$cmd" = reload || exit 1
 echo '{"ok":true,"status":{"base":"base"}}'
done
`), 0700); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, t.TempDir(), engine)
	if err := m.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	prepared := m.prepareManagedApply(context.Background(), configurationApplyParams{
		Name: "Managed keyboard", Model: ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)"},
	})
	preparation, ok := prepared.result.(managedApplyPreparation)
	if prepared.err != nil || !ok {
		t.Fatalf("apply was not prepared: %#v", prepared)
	}
	validation := runManagedApplyValidation(context.Background(), preparation)
	if validation.Outcome != ValidationValid {
		t.Fatalf("apply validation failed: %#v", validation)
	}
	m.kmonad = controlledTestEngine()
	t.Setenv("KDM_ENGINE_SETTINGS", `{"`+preparation.configuration.ID+`":{"control":true}}`)
	result := m.finishManagedApply(context.Background(), preparation, validation)
	operation := operationFromCommandResult(t, result)
	if operation.State != OperationSucceeded || operation.ReasonCode != ReasonOperationSucceeded {
		t.Fatalf("apply did not confirm activation: %#v", operation)
	}
	configuration := m.managedConfigs[operation.Resource.ID]
	path := m.managedConfigurationPath(configuration)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o400 {
		t.Fatalf("managed revision was not immutable: info=%#v err=%v", info, err)
	}
	if m.states[path] == nil || m.states[path].process == nil {
		t.Fatalf("managed revision was not supervised: %#v", m.states[path])
	}
	content, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(content), "output (uinput-sink \"") {
		t.Fatalf("managed revision omitted its manager-owned output: %q, %v", content, err)
	}
	if configuration.ActiveRevision != configuration.ContentRevision {
		t.Fatalf("confirmed active revision was not persisted: %#v", configuration)
	}
	reopened := &manager{managedConfigs: make(map[string]managedConfiguration)}
	if err := reopened.openManagedConfigurationStore(filepath.Dir(m.managedConfigDir)); err != nil {
		t.Fatal(err)
	}
	if persisted := reopened.managedConfigs[configuration.ID]; persisted.ActiveRevision != configuration.ContentRevision {
		t.Fatalf("active revision was not durable across restart: %#v", persisted)
	}
	listed := m.configurationList()
	if len(listed) != 1 || listed[0].DesiredRevision != configuration.Revision || listed[0].ActiveRevision != configuration.ContentRevision || listed[0].LastOperation == nil || listed[0].LastOperation.ID != operation.ID || listed[0].LastOperation.State != OperationSucceeded {
		t.Fatalf("configuration state does not distinguish active state and operation: %#v", listed)
	}
	if _, err := os.Stat(preparation.snapshotPath); err != nil {
		t.Fatalf("validated launch snapshot was removed before the process stopped: %v", err)
	}
	original := m.states[path].process
	updated := configuration.Model
	updated.Behavior = "(defsrc a)\n(deflayer base b)"
	request := m.prepareManagedApply(t.Context(), configurationApplyParams{ConfigurationID: configuration.ID, ExpectedRevision: &configuration.Revision, Model: updated})
	next := request.result.(managedApplyPreparation)
	op := operationFromCommandResult(t, m.finishManagedApply(t.Context(), next, runManagedApplyValidation(t.Context(), next)))
	active := m.managedConfigs[configuration.ID]
	state := m.states[m.managedConfigurationPath(active)]
	if op.State != OperationSucceeded || active.ActiveRevision != 2 || state == nil || state.process != original || m.states[path] != nil {
		t.Fatalf("managed reload failed: %#v", op)
	}
	if old, err := os.ReadFile(path); err != nil || string(old) != string(content) {
		t.Fatal("prior immutable revision changed")
	}
	if got, err := os.ReadFile(original.launchPath); err != nil || string(got) != string(next.content) {
		t.Fatal("live snapshot differs from committed revision")
	}

}

func TestManagedConfigurationStoreKeepsLastCommittedRevisionAfterInterruptedUpdate(t *testing.T) {
	m := &manager{managedConfigs: make(map[string]managedConfiguration)}
	if err := m.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	configuration := managedConfiguration{Version: managedConfigurationStoreVersion, ID: "cfg_0123456789abcdef0123456789abcdef", Name: "Keyboard", Model: ManagedConfigurationModel{DeviceID: "dev_1", Behavior: "(defsrc a)"}, Revision: 1, Enabled: true}
	content := []byte("first")
	configuration.Digest = configurationDigest(content)
	if err := m.storeManagedConfiguration(configuration, content); err != nil {
		t.Fatal(err)
	}
	next := configuration
	next.Revision = 2
	next.Digest = configurationDigest([]byte("second"))
	if err := writeAtomicPrivateFile(m.managedConfigurationPath(next), []byte("second"), 0o400); err != nil {
		t.Fatal(err)
	}
	reopened := &manager{managedConfigs: make(map[string]managedConfiguration)}
	if err := reopened.openManagedConfigurationStore(filepath.Dir(m.managedConfigDir)); err != nil {
		t.Fatal(err)
	}
	if got := reopened.managedConfigs[configuration.ID]; got.Revision != 1 {
		t.Fatalf("uncommitted revision became active after restart: %#v", got)
	}
}

func TestManagedApplyRollsBackAfterActivationFailure(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	keyboard := platform.KeyboardDevice{Identity: "topology:rollback", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then exit 0; fi
if grep -q activation-failure "$1"; then exit 1; fi
trap 'exit 0' TERM INT
while :; do sleep 0.01; done`)
	m := testManager(t, t.TempDir(), command)
	if err := m.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	initial := m.prepareManagedApply(context.Background(), configurationApplyParams{
		Name: "Keyboard", Model: ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)"},
	})
	first, ok := initial.result.(managedApplyPreparation)
	if initial.err != nil || !ok {
		t.Fatalf("initial apply was not prepared: %#v", initial)
	}
	if result := m.finishManagedApply(context.Background(), first, runManagedApplyValidation(context.Background(), first)); operationFromCommandResult(t, result).State != OperationSucceeded {
		t.Fatalf("initial apply did not succeed: %#v", result)
	}
	configuration := m.managedConfigs[first.configuration.ID]
	previousPath := m.managedConfigurationPath(configuration)
	if m.states[previousPath] == nil || m.states[previousPath].process == nil {
		t.Fatal("known-good revision was not running")
	}
	revision := configuration.Revision
	updateModel := ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc activation-failure)"}
	params, err := json.Marshal(configurationApplyParams{ConfigurationID: configuration.ID, ExpectedRevision: &revision, Model: updateModel})
	if err != nil {
		t.Fatal(err)
	}
	key, fingerprint, apiErr := idempotencyIdentity(apiRequest{Method: "configuration.update", IdempotencyKey: "rollback-on-restart", Params: params})
	if apiErr != nil {
		t.Fatal(apiErr)
	}
	admitted := m.admitIdempotentMutation(key, fingerprint)
	if admitted.err != nil {
		t.Fatal(admitted.err)
	}
	update := m.prepareManagedApply(context.Background(), configurationApplyParams{
		ConfigurationID: configuration.ID, ExpectedRevision: &revision,
		Model: updateModel, operationID: admitted.result.(mutationAdmission).record.Operation.ID,
	})
	next, ok := update.result.(managedApplyPreparation)
	if update.err != nil || !ok {
		t.Fatalf("update apply was not prepared: %#v", update)
	}
	result := m.finishManagedApply(context.Background(), next, runManagedApplyValidation(context.Background(), next))
	if recorded := m.completeIdempotentMutation(key, result); recorded.err != nil {
		t.Fatal(recorded.err)
	}
	operation := operationFromCommandResult(t, result)
	if operation.State != OperationRolledBack || operation.ReasonCode != ReasonRuntimeRollbackSucceeded || operation.ConfigurationRevision != revision {
		t.Fatalf("activation failure was not rolled back: %#v", operation)
	}
	if restored := m.managedConfigs[configuration.ID]; restored.Revision != revision {
		t.Fatalf("previous durable revision was not restored: %#v", restored)
	}
	if restored := m.managedConfigs[configuration.ID]; restored.ActiveRevision != restored.ContentRevision {
		t.Fatalf("rolled-back state lost the known-good active revision: %#v", restored)
	}
	listed := m.configurationList()
	if len(listed) != 1 || listed[0].DesiredRevision != revision || listed[0].ActiveRevision != revision || listed[0].LastOperation == nil || listed[0].LastOperation.ID != operation.ID || listed[0].LastOperation.State != OperationRolledBack {
		t.Fatalf("rolled-back operation was not retained in configuration state: %#v", listed)
	}
	waitFor(t, func() bool {
		state := m.states[previousPath]
		return state != nil && state.process != nil && m.processHealthy(previousPath, state.process)
	})
	restarted := &manager{operations: make(map[string]Operation)}
	if err := restarted.openManagedConfigurationStore(filepath.Dir(m.managedConfigDir)); err != nil {
		t.Fatal(err)
	}
	stored := restarted.identificationOperation(operation.ID)
	if stored.err != nil || stored.result.(map[string]Operation)["operation"].State != OperationRolledBack {
		t.Fatalf("rollback outcome was not durable: %#v", stored)
	}
}

func TestManagedConfigurationLifecycleStopsOnlyItsTarget(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	keyboard := platform.KeyboardDevice{Identity: "topology:lifecycle", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	if err := m.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	prepared := m.prepareManagedApply(context.Background(), configurationApplyParams{
		Name: "Keyboard", Model: ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)"},
	})
	created, ok := prepared.result.(managedApplyPreparation)
	if prepared.err != nil || !ok {
		t.Fatalf("create was not prepared: %#v", prepared)
	}
	if operation := operationFromCommandResult(t, m.finishManagedApply(context.Background(), created, runManagedApplyValidation(context.Background(), created))); operation.State != OperationSucceeded {
		t.Fatalf("create did not activate: %#v", operation)
	}
	configuration := m.managedConfigs[created.configuration.ID]
	path := m.managedConfigurationPath(configuration)
	disabled := operationFromCommandResult(t, m.setManagedConfigurationEnabled(context.Background(), configurationSetEnabledParams{
		ConfigurationID: configuration.ID, ExpectedRevision: configuration.Revision, Enabled: false,
	}))
	if disabled.Kind != OperationLifecycle || disabled.ConfigurationRevision != configuration.Revision+1 || m.managedConfigs[configuration.ID].Enabled {
		t.Fatalf("disable did not persist desired state: %#v", disabled)
	}
	if state := m.managedConfigs[configuration.ID]; state.ActiveRevision != configuration.ContentRevision {
		t.Fatalf("disable discarded the known-good active revision: %#v", state)
	}
	if state := m.states[path]; state != nil {
		t.Fatalf("disable did not stop target configuration: %#v", state)
	}
	enabled := operationFromCommandResult(t, m.setManagedConfigurationEnabled(context.Background(), configurationSetEnabledParams{
		ConfigurationID: configuration.ID, ExpectedRevision: disabled.ConfigurationRevision, Enabled: true,
	}))
	if enabled.ConfigurationRevision != disabled.ConfigurationRevision+1 || !m.managedConfigs[configuration.ID].Enabled {
		t.Fatalf("enable did not restore desired state: %#v", enabled)
	}
	if state := m.states[path]; state == nil || state.process == nil {
		t.Fatalf("enable did not reconcile the target configuration: %#v", state)
	}
	deleted := operationFromCommandResult(t, m.deleteManagedConfiguration(context.Background(), configurationDeleteParams{
		ConfigurationID: configuration.ID, ExpectedRevision: enabled.ConfigurationRevision,
	}))
	if deleted.ConfigurationRevision != 0 || deleted.Kind != OperationLifecycle {
		t.Fatalf("delete did not return a terminal lifecycle operation: %#v", deleted)
	}
	if _, exists := m.managedConfigs[configuration.ID]; exists {
		t.Fatalf("deleted configuration remains in manager state: %#v", m.managedConfigs)
	}
	if _, err := os.Stat(filepath.Join(m.managedConfigDir, configuration.ID)); !os.IsNotExist(err) {
		t.Fatalf("deleted revision directory remains: %v", err)
	}
}

func TestCLIValidationAndManagedCreateReachTheManagerAPI(t *testing.T) {
	runtime := t.TempDir()
	if err := os.Chmod(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	socketPath, err := host.APISocketPath()
	if err != nil {
		t.Fatal(err)
	}
	owner := testManager(t, t.TempDir(), fakeKMonad(t))
	owner.maxConfigBytes = defaultMaxConfigBytes
	owner.maxConfigs = 128
	owner.operations = make(map[string]Operation)
	if err := owner.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	runContext, cancel := context.WithCancel(context.Background())
	owner.runContext = runContext
	commandsDone := make(chan struct{})
	go func() {
		defer close(commandsDone)
		for {
			select {
			case <-runContext.Done():
				return
			case command := <-owner.commands:
				owner.executeCommand(command)
			}
		}
	}()
	server, err := startAPIServer(socketPath, "test", owner)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	go server.run(runContext)
	t.Cleanup(func() {
		cancel()
		select {
		case <-server.finished:
		case <-time.After(time.Second):
			t.Error("CLI API server did not stop")
		}
		select {
		case <-commandsDone:
		case <-time.After(time.Second):
			t.Error("CLI command owner did not stop")
		}
	})
	candidate := filepath.Join(t.TempDir(), "candidate.kbd")
	if err := os.WriteFile(candidate, []byte("(defcfg input (device-file \"/dev/full\"))\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(t.TempDir(), "stale-model.json")
	if err := os.WriteFile(model, []byte(`{"device_id":"dev_stale","behavior":"(defsrc a)"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	output := captureStdout(t, func() {
		if code := Run(runContext, []string{"validate", "file", candidate, "--json"}, "test"); code != 0 {
			t.Errorf("validate CLI returned %d", code)
		}
		if code := Run(runContext, []string{"config", "create", model, "--name", "CLI keyboard", "--json"}, "test"); code != 1 {
			t.Errorf("config create CLI returned %d", code)
		}
		if code := Run(runContext, []string{"config", "list", "--json"}, "test"); code != 0 {
			t.Errorf("config list CLI returned %d", code)
		}
		if code := Run(runContext, []string{"snapshot", "--json"}, "test"); code != 0 {
			t.Errorf("snapshot CLI returned %d", code)
		}
		if code := Run(runContext, []string{"manager", "get", "--json"}, "test"); code != 0 {
			t.Errorf("manager get CLI returned %d", code)
		}
	})
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 5 {
		t.Fatalf("CLI emitted %d JSON documents: %q", len(lines), output)
	}
	var validation struct {
		Validation ValidationResult `json:"validation"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &validation); err != nil || validation.Validation.Outcome != ValidationValid {
		t.Fatalf("validate CLI did not reach the core validator: %#v, %v", validation, err)
	}
	var applied struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &applied); err != nil || applied.Operation.Kind != OperationApply || applied.Operation.State != OperationRejected || applied.Operation.Validation == nil {
		t.Fatalf("config create CLI did not return the core rejection operation: %#v, %v", applied, err)
	}
	var listed struct {
		Configurations []Configuration `json:"configurations"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &listed); err != nil || len(listed.Configurations) != 0 {
		t.Fatalf("config list CLI did not return the manager inventory: %#v, %v", listed, err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal([]byte(lines[3]), &snapshot); err != nil || snapshot.StateRevision == 0 || len(snapshot.Operations) != 1 || snapshot.Operations[0].ID != applied.Operation.ID {
		t.Fatalf("snapshot CLI did not return authoritative manager state: %#v, %v", snapshot, err)
	}
	var info ManagerInfo
	if err := json.Unmarshal([]byte(lines[4]), &info); err != nil || info.ManagerVersion != "test" || info.ServerID == "" || len(info.Capabilities) != 14 || len(info.Limitations) != 4 || info.PlatformVersion == "" || info.BackendVersion != "evdev" || info.EventCursor.ServerID != info.ServerID {
		t.Fatalf("manager get CLI did not return public manager metadata: %#v, %v", info, err)
	}
}

func TestRemainingCLIManagerCommandsReachTheManagerAPI(t *testing.T) {
	previousKeyboards, previousObserver := listKeyboards, keypressObserver
	previousCapabilities := inputKeyCapabilities
	previousLogOutput := logOutput
	logOutput = io.Discard
	defer func() {
		listKeyboards = previousKeyboards
		keypressObserver = previousObserver
		inputKeyCapabilities = previousCapabilities
		logOutput = previousLogOutput
	}()
	runtime := t.TempDir()
	if err := os.Chmod(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	// Child KMonad output must not inherit captureStdout's pipe while managed
	// lifecycle commands intentionally leave their fake processes running.
	t.Setenv("KMONAD_LOG_FORMAT", "json")
	primary := platform.KeyboardDevice{Identity: "topology:cli-primary", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	externalKeyboard := platform.KeyboardDevice{Identity: "topology:cli-external", IdentityStability: "topology", NodePath: "/dev/zero", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) {
		return []platform.KeyboardDevice{primary, externalKeyboard}, nil
	}
	keypressObserver = func(string) (platform.KeypressObserver, error) {
		return testKeypressObserver{results: make(chan error)}, nil
	}
	inputKeyCapabilities = func(string) ([]platform.KeyCode, error) {
		return []platform.KeyCode{platform.KeyA, platform.Key102ND, platform.KeyCode(0x100)}, nil
	}
	configDir := t.TempDir()
	externalPath := filepath.Join(configDir, "adoptable.kbd")
	writeKBD(t, externalPath, "/dev/zero")
	owner := testManager(t, configDir, fakeKMonad(t))
	owner.maxConfigBytes, owner.maxConfigs = defaultMaxConfigBytes, 128
	owner.operations = make(map[string]Operation)
	if err := owner.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	runContext, cancel := context.WithCancel(context.Background())
	owner.runContext = runContext
	commandsDone := make(chan struct{})
	go func() {
		defer close(commandsDone)
		for {
			select {
			case <-runContext.Done():
				return
			case command := <-owner.commands:
				owner.executeCommand(command)
			}
		}
	}()
	socketPath, err := host.APISocketPath()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	server, err := startAPIServer(socketPath, "test", owner)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	go server.run(runContext)
	t.Cleanup(func() {
		cancel()
		select {
		case <-server.finished:
		case <-time.After(time.Second):
			t.Error("API server did not stop")
		}
		select {
		case <-commandsDone:
		case <-time.After(time.Second):
			t.Error("test command owner did not stop")
		}
	})
	runJSON := func(arguments ...string) []byte {
		t.Helper()
		output := captureStdout(t, func() {
			if code := Run(runContext, append(arguments, "--json"), "test"); code != 0 {
				t.Errorf("%q returned %d", arguments, code)
			}
		})
		return []byte(strings.TrimSpace(output))
	}
	if result := owner.submitCommand(runContext, func(_ context.Context, m *manager) commandResult {
		for index := 0; index <= maxRetainedEvents; index++ {
			m.publishEvent(EventOperationChanged, ResourceRef{Kind: ResourceOperation, ID: strconv.Itoa(index)}, ReasonOperationSucceeded, map[string]any{})
		}
		return commandResult{}
	}); result.err != nil {
		t.Fatalf("could not seed retained events: %#v", result)
	}
	streamCtx, cancelStream := context.WithTimeout(runContext, 3*time.Second)
	defer cancelStream()
	observed := false
	failure := followState(streamCtx, streamConsumer{snapshot: func(s Snapshot) (bool, error) {
		if s.EventCursor.Cursor == "" {
			t.Fatal("missing resume token")
		}
		owner.submitCommand(streamCtx, func(_ context.Context, m *manager) commandResult {
			m.publishEvent(EventOperationChanged, ResourceRef{Kind: ResourceOperation, ID: "between"}, ReasonOperationSucceeded, nil)
			return commandResult{}
		})
		return false, nil
	}, event: func(e Event) (bool, error) {
		observed = e.Resource.ID == "between" && e.Cursor != ""
		return observed, nil
	}})
	if failure != nil || !observed {
		t.Fatalf("lost event between snapshot and subscription: %v", failure)
	}
	var resync Event
	if err := json.Unmarshal(runJSON("events", "subscribe", "--after", "0", "--server", "srv_previous"), &resync); err != nil || resync.Type != EventManagerResyncRequired {
		t.Fatalf("events CLI did not receive a bounded resynchronization event: %#v, %v", resync, err)
	}
	var devices struct {
		Devices []Device `json:"devices"`
	}
	if err := json.Unmarshal(runJSON("devices"), &devices); err != nil || len(devices.Devices) != 2 {
		t.Fatalf("devices CLI did not enumerate the simulated keyboards: %#v, %v", devices, err)
	}
	var tree struct {
		Parents []keyboardParent `json:"parents"`
	}
	if err := json.Unmarshal(runJSON("devices", "--tree"), &tree); err != nil || len(tree.Parents) != 2 {
		t.Fatalf("device tree did not preserve standalone keyboards: %#v, %v", tree, err)
	}
	var identification struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("identify", "start", opaqueDeviceID(primary.Identity), "--timeout", "1"), &identification); err != nil || identification.Operation.State != OperationWaiting {
		t.Fatalf("identify start CLI did not reach the manager: %#v, %v", identification, err)
	}
	var identifiedStatus struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("operation", "get", identification.Operation.ID), &identifiedStatus); err != nil || identifiedStatus.Operation.State != OperationWaiting {
		t.Fatalf("identify status CLI did not read the waiting operation: %#v, %v", identifiedStatus, err)
	}
	var cancelled struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("identify", "cancel", identification.Operation.ID), &cancelled); err != nil || cancelled.Operation.State != OperationCancelled {
		t.Fatalf("identify cancel CLI did not cancel the operation: %#v, %v", cancelled, err)
	}
	var inputScan InputScan
	if err := json.Unmarshal(runJSON("inputscan", "get", opaqueDeviceID(primary.Identity)), &inputScan); err != nil || inputScan.TokenNamespace != tokenNamespaceKMonadV1 || strings.Join(inputScan.Keys, ",") != "102nd,a" || inputScan.UnmappedCount != 1 {
		t.Fatalf("inputscan get CLI did not read the device capabilities: %#v, %v", inputScan, err)
	}
	var probe struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("inputscan", "probe", opaqueDeviceID(primary.Identity), "102nd", "--timeout", "1"), &probe); err != nil || probe.Operation.Kind != OperationProbe || probe.Operation.State != OperationWaiting {
		t.Fatalf("inputscan probe CLI did not reach the manager: %#v, %v", probe, err)
	}
	var probeStatus struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("inputscan", "status", probe.Operation.ID), &probeStatus); err != nil || probeStatus.Operation.State != OperationWaiting {
		t.Fatalf("inputscan status CLI did not read the waiting operation: %#v, %v", probeStatus, err)
	}
	var probeCancelled struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("operation", "cancel", probe.Operation.ID), &probeCancelled); err != nil || probeCancelled.Operation.State != OperationCancelled {
		t.Fatalf("inputscan cancel CLI did not cancel the operation: %#v, %v", probeCancelled, err)
	}
	modelOne := filepath.Join(t.TempDir(), "one.json")
	modelTwo := filepath.Join(t.TempDir(), "two.json")
	if err := os.WriteFile(modelOne, []byte(`{"device_id":"`+opaqueDeviceID(primary.Identity)+`","behavior":"(defsrc a)"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelTwo, []byte(`{"device_id":"`+opaqueDeviceID(primary.Identity)+`","behavior":"(defsrc b)"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var validation struct {
		Validation ValidationResult `json:"validation"`
	}
	if err := json.Unmarshal(runJSON("validate", "model", modelOne), &validation); err != nil || validation.Validation.Outcome != ValidationValid {
		t.Fatalf("validate model CLI did not reach the manager: %#v, %v", validation, err)
	}
	var created struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "create", modelOne, "--name", "CLI keyboard", "--idempotency-key", "cli-create-1"), &created); err != nil || created.Operation.State != OperationSucceeded {
		t.Fatalf("config create CLI did not activate: %#v, %v", created, err)
	}
	if !strings.Contains(string(runJSON("config", "get", created.Operation.Resource.ID)), created.Operation.Resource.ID) {
		t.Fatal("configuration lookup missing ID")
	}
	if !strings.Contains(string(runJSON("device", "get", opaqueDeviceID(primary.Identity))), opaqueDeviceID(primary.Identity)) {
		t.Fatal("device lookup missing ID")
	}
	if !strings.Contains(string(runJSON("config", "diff", created.Operation.Resource.ID, modelTwo)), `"field":"behavior"`) {
		t.Fatal("missing behavior diff")
	}
	var editable modelResult
	if err := json.Unmarshal(runJSON("config", "model", created.Operation.Resource.ID), &editable); err != nil || editable.Model.Behavior != "(defsrc a)" || editable.Revision != created.Operation.ConfigurationRevision {
		t.Fatalf("editable model: %#v %v", editable, err)
	}
	var externalContent configurationContentResult
	externalBytes, err := os.ReadFile(externalPath)
	if err != nil {
		t.Fatal(err)
	}
	externalRevision := externalContentRevision(externalBytes)
	if err := json.Unmarshal(runJSON("config", "read", opaqueExternalConfigurationID(externalPath), "--revision", strconv.FormatUint(externalRevision, 10)), &externalContent); err != nil || externalContent.Ownership != ConfigurationExternal || externalContent.ContentRevision != externalRevision || externalContent.Content == "" {
		t.Fatalf("external content CLI result: %#v, %v", externalContent, err)
	}
	var exported configurationExportResult
	if err := json.Unmarshal(runJSON("config", "export", created.Operation.Resource.ID, managerRenderedKBDFormat), &exported); err != nil || exported.Format != managerRenderedKBDFormat || exported.Content == "" || exported.Digest == "" {
		t.Fatalf("managed export CLI result: %#v, %v", exported, err)
	}
	var replayed struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "create", modelOne, "--name", "CLI keyboard", "--idempotency-key", "cli-create-1"), &replayed); err != nil || replayed.Operation.ID != created.Operation.ID {
		t.Fatalf("CLI did not replay its durable operation: %#v, %v", replayed, err)
	}
	var updated struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "update", created.Operation.Resource.ID, strconv.FormatUint(created.Operation.ConfigurationRevision, 10), modelTwo, "--idempotency-key", "cli-update-1"), &updated); err != nil || updated.Operation.State != OperationSucceeded {
		t.Fatalf("config update CLI did not activate: %#v, %v", updated, err)
	}
	if err := json.Unmarshal(runJSON("config", "update", created.Operation.Resource.ID, strconv.FormatUint(created.Operation.ConfigurationRevision, 10), modelTwo, "--idempotency-key", "cli-update-1"), &replayed); err != nil || replayed.Operation.ID != updated.Operation.ID {
		t.Fatalf("config update retry did not replay the original operation: %#v, %v", replayed, err)
	}
	if !strings.Contains(string(runJSON("operation", "wait", updated.Operation.ID, "--timeout", "1")), updated.Operation.ID) {
		t.Fatal("operation wait missed terminal update")
	}
	var history revisionHistory
	if err := json.Unmarshal(runJSON("config", "history", created.Operation.Resource.ID), &history); err != nil || len(history.Revisions) != 2 || history.Revisions[1].Revision != 1 || !history.Revisions[1].Activated {
		t.Fatalf("history: %+v %v", history, err)
	}
	rollbackArgs := []string{"config", "rollback", created.Operation.Resource.ID, "--to", "1", "--revision", strconv.FormatUint(updated.Operation.ConfigurationRevision, 10), "--idempotency-key", "restore-one"}
	if err := json.Unmarshal(runJSON(rollbackArgs...), &updated); err != nil || updated.Operation.Kind != OperationRollback || updated.Operation.State != OperationSucceeded || updated.Operation.ConfigurationRevision != 3 {
		t.Fatalf("rollback: %+v %v", updated, err)
	}
	if err := json.Unmarshal(runJSON(rollbackArgs...), &replayed); err != nil || replayed.Operation.ID != updated.Operation.ID {
		t.Fatal("rollback replay failed")
	}
	if err := json.Unmarshal(runJSON("config", "model", created.Operation.Resource.ID), &editable); err != nil || editable.Model.Behavior != "(defsrc a)" {
		t.Fatal("rollback did not restore model")
	}
	var disabled struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "disable", created.Operation.Resource.ID, strconv.FormatUint(updated.Operation.ConfigurationRevision, 10)), &disabled); err != nil || disabled.Operation.State != OperationSucceeded {
		t.Fatalf("config disable CLI did not update desired state: %#v, %v", disabled, err)
	}
	var enabled struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "enable", created.Operation.Resource.ID, strconv.FormatUint(disabled.Operation.ConfigurationRevision, 10)), &enabled); err != nil || enabled.Operation.State != OperationSucceeded {
		t.Fatalf("config enable CLI did not restore desired state: %#v, %v", enabled, err)
	}
	var applied struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("apply", modelOne, "--id", created.Operation.Resource.ID, "--revision", strconv.FormatUint(enabled.Operation.ConfigurationRevision, 10)), &applied); err != nil || applied.Operation.State != OperationSucceeded {
		t.Fatalf("apply CLI did not update the managed configuration: %#v, %v", applied, err)
	}
	var deleted struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "delete", created.Operation.Resource.ID, strconv.FormatUint(applied.Operation.ConfigurationRevision, 10)), &deleted); err != nil || deleted.Operation.State != OperationSucceeded {
		t.Fatalf("config delete CLI did not remove the managed configuration: %#v, %v", deleted, err)
	}
	if _, apiErr, err := requestManagerAPI("configuration.adopt", map[string]string{"configuration_id": opaqueExternalConfigurationID(externalPath)}); err != nil || apiErr == nil || apiErr.Code != "invalid_request" {
		t.Fatalf("adoption without a revision: %v %v", apiErr, err)
	}
	var adopted struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(runJSON("config", "adopt", opaqueExternalConfigurationID(externalPath), strconv.FormatUint(externalRevision, 10), "--name", "Imported keyboard", "--idempotency-key", "cli-adopt-1"), &adopted); err != nil || adopted.Operation.Kind != OperationAdopt || adopted.Operation.State != OperationSucceeded {
		t.Fatalf("config adopt CLI did not safely hand off the external configuration: %#v, %v", adopted, err)
	}
	if err := json.Unmarshal(runJSON("config", "adopt", opaqueExternalConfigurationID(externalPath), strconv.FormatUint(externalRevision, 10), "--name", "Imported keyboard", "--idempotency-key", "cli-adopt-1"), &replayed); err != nil || replayed.Operation.ID != adopted.Operation.ID {
		t.Fatalf("config adopt retry did not replay the original operation: %#v, %v", replayed, err)
	}
}

func TestConfigurationInventoryKeepsExternalFilesReadOnlyAndDetectsManagedTampering(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	keyboard := platform.KeyboardDevice{Identity: "topology:inventory", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	configDir := t.TempDir()
	externalPath := filepath.Join(configDir, "external.kbd")
	writeKBD(t, externalPath, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	stateDir := t.TempDir()
	if err := m.openManagedConfigurationStore(stateDir); err != nil {
		t.Fatal(err)
	}
	m.refreshDevices()
	configurations := m.configurationList()
	if len(configurations) != 1 || configurations[0].Ownership != ConfigurationExternal || configurations[0].Name != "external.kbd" || configurations[0].DeviceID != opaqueDeviceID(keyboard.Identity) {
		t.Fatalf("external inventory is incomplete: %#v", configurations)
	}
	public, err := json.Marshal(configurations[0])
	if err != nil || bytes.Contains(public, []byte(configDir)) || bytes.Contains(public, []byte("/dev/")) {
		t.Fatalf("external inventory leaked a private locator: %s, %v", public, err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "external-configurations.json")); err != nil {
		t.Fatalf("external inventory was not persisted privately: %v", err)
	}

	managed := managedConfiguration{Version: managedConfigurationStoreVersion, Ownership: ConfigurationManaged,
		ID: "cfg_0123456789abcdef0123456789abcdef", Name: "Managed", Model: ManagedConfigurationModel{DeviceID: opaqueDeviceID(keyboard.Identity), Behavior: "(defsrc a)"},
		Revision: 1, ContentRevision: 1, Enabled: true}
	content := []byte("(defcfg input (device-file \"/dev/null\"))\n(defsrc a)\n")
	managed.Digest = configurationDigest(content)
	if err := m.storeManagedConfiguration(managed, content); err != nil {
		t.Fatal(err)
	}
	managedPath := m.managedConfigurationPath(managed)
	if err := os.Chmod(managedPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(managedPath, []byte("changed outside manager"), 0o600); err != nil {
		t.Fatal(err)
	}
	configurations = m.configurationList()
	var found *Configuration
	for index := range configurations {
		if configurations[index].ID == managed.ID {
			found = &configurations[index]
			break
		}
	}
	if found == nil || found.Runtime.ReasonCode != ReasonConfigurationChanged || found.Runtime.Phase != RuntimeFailed {
		t.Fatalf("managed tampering was not exposed: %#v", found)
	}
	revision := managed.Revision
	result := m.prepareManagedApply(context.Background(), configurationApplyParams{ConfigurationID: managed.ID, ExpectedRevision: &revision, Model: managed.Model})
	operation := operationFromCommandResult(t, result)
	if operation.State != OperationRejected || operation.Validation == nil || operation.Validation.ReasonCode != ReasonConfigurationChanged {
		t.Fatalf("tampered managed revision was accepted for update: %#v", operation)
	}
}

func TestExternalConfigurationAdoptionPreservesSourceAndHandsOffSupervision(t *testing.T) {
	previous := listKeyboards
	defer func() { listKeyboards = previous }()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	keyboard := platform.KeyboardDevice{Identity: "topology:adopt", IdentityStability: "topology", NodePath: "/dev/null", Availability: platform.DeviceConnected}
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return []platform.KeyboardDevice{keyboard}, nil }
	configDir := t.TempDir()
	externalPath := filepath.Join(configDir, "external.kbd")
	content := []byte("(defcfg\n  input (device-file \"/dev/null\")\n)\n(defsrc a)\n")
	if err := os.WriteFile(externalPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, configDir, fakeKMonad(t))
	if err := m.openManagedConfigurationStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m.refreshDevices()
	m.refreshExternalConfigurationRegistry()
	externalID := opaqueExternalConfigurationID(externalPath)
	params := configurationAdoptParams{ConfigurationID: externalID, ExpectedRevision: externalContentRevision(content), Name: "Adopted keyboard"}
	if err := os.WriteFile(externalPath, append(content, []byte("\n;; edited")...), 0600); err != nil {
		t.Fatal(err)
	}
	if stale := m.prepareExternalAdoption(context.Background(), params); stale.err == nil || stale.err.Code != "stale_revision" {
		t.Fatalf("adopted intervening edit: %#v", stale)
	}
	if err := os.WriteFile(externalPath, content, 0600); err != nil {
		t.Fatal(err)
	}
	prepared := m.prepareExternalAdoption(context.Background(), params)
	preparation, ok := prepared.result.(managedApplyPreparation)
	if prepared.err != nil || !ok {
		t.Fatalf("adoption was not prepared: %#v", prepared)
	}
	result := m.finishManagedApply(context.Background(), preparation, runManagedApplyValidation(context.Background(), preparation))
	operation := operationFromCommandResult(t, result)
	if operation.Kind != OperationAdopt || operation.State != OperationSucceeded {
		t.Fatalf("adoption did not complete: %#v", operation)
	}
	if data, err := os.ReadFile(externalPath); err != nil || string(data) != string(content) {
		t.Fatalf("adoption modified external source: %q, %v", data, err)
	}
	external := m.externalConfigs[externalID]
	if external.AdoptedBy != operation.Resource.ID || external.AdoptedSignature != external.Signature {
		t.Fatalf("external hand-off was not persisted: %#v", external)
	}
	paths, err := m.configurationPaths()
	if err != nil || slices.Contains(paths, externalPath) || !slices.Contains(paths, m.managedConfigurationPath(m.managedConfigs[operation.Resource.ID])) {
		t.Fatalf("adoption did not hand off configuration paths: %#v, %v", paths, err)
	}
	if state := m.states[m.managedConfigurationPath(m.managedConfigs[operation.Resource.ID])]; state == nil || state.process == nil {
		t.Fatalf("managed adopted configuration was not supervised: %#v", state)
	}
	if err := os.WriteFile(externalPath, append(content, []byte("; edited externally\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	m.refreshExternalConfigurationRegistry()
	if m.externalConfigs[externalID].AdoptedBy != "" {
		t.Fatalf("external edit did not revoke the source hand-off: %#v", m.externalConfigs[externalID])
	}
	paths, err = m.configurationPaths()
	if err != nil || !slices.Contains(paths, externalPath) {
		t.Fatalf("external edit did not restore read-only external inventory: %#v, %v", paths, err)
	}
	deleted := m.deleteManagedConfiguration(context.Background(), configurationDeleteParams{ConfigurationID: operation.Resource.ID, ExpectedRevision: operation.ConfigurationRevision})
	if deleted.err != nil {
		t.Fatalf("adopted managed configuration could not be deleted: %#v", deleted)
	}
	paths, err = m.configurationPaths()
	if err != nil || !slices.Contains(paths, externalPath) {
		t.Fatalf("deleting the adoption did not restore external supervision: %#v, %v", paths, err)
	}
}

func TestManagedModelFromExternalRejectsLossyInputForms(t *testing.T) {
	for _, content := range []string{
		"(defcfg input (device-file \"/dev/null\") output (uinput-sink \"x\"))\n(defsrc a)",
		"(defcfg input (device-file \"/dev/null\"))\n(defcfg fallthrough true)",
		"(defcfg input (device-file \"/dev/null\"))\n(device-file \"/dev/null\")",
	} {
		if _, err := managedModelFromExternal([]byte(content), "dev_0123"); err == nil {
			t.Fatalf("lossy external configuration was accepted: %q", content)
		}
	}
}

func TestConfigurationRuntimeIncludesScheduledRetry(t *testing.T) {
	retryAt := time.Now().Add(time.Minute).Round(0)
	m := &manager{states: map[string]*configState{
		"managed.kbd": {phase: phaseWaiting, retryAfter: retryAt, failures: 2},
	}}
	runtime := m.runtimeForConfiguration("managed.kbd", "dev_0123", true)
	if runtime.Phase != RuntimeWaiting || runtime.RetryAt == nil || !runtime.RetryAt.Equal(retryAt) || runtime.FailureCount != 2 {
		t.Fatalf("scheduled retry was not exposed: %#v", runtime)
	}
}

func operationFromCommandResult(t *testing.T, result commandResult) Operation {
	t.Helper()
	if result.err != nil {
		t.Fatalf("unexpected command error: %#v", result.err)
	}
	response, ok := result.result.(map[string]Operation)
	if !ok {
		t.Fatalf("unexpected command result: %#v", result.result)
	}
	return response["operation"]
}

func scriptCommand(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kmonad-test")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}

func TestEnvironmentValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(path, []byte("# comment\r\n KMONAD_CONFIG_DIR = \"/tmp/kmonad\"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	value, err := environmentValue(path, "KMONAD_CONFIG_DIR")
	if err != nil {
		t.Fatal(err)
	}
	if value != "/tmp/kmonad" {
		t.Fatalf("expected /tmp/kmonad, got %q", value)
	}
}

func TestEventResumeRequiresBothCursorFields(t *testing.T) {
	for _, args := range [][]string{{"--after", "0"}, {"--server", "srv_one"}} {
		if code := eventsCLI(context.Background(), append([]string{"subscribe"}, args...), true); code != 2 {
			t.Fatalf("partial cursor %v returned %d", args, code)
		}
	}
	if params, err := parseEventCursor(json.RawMessage(`{}`)); err != nil || params.AfterEventID != nil {
		t.Fatalf("live-only subscription: %#v %v", params, err)
	}
}

func TestParseCLIInvocationAcceptsJSONForEveryPosition(t *testing.T) {
	tests := []struct {
		arguments []string
		expected  []string
	}{
		{arguments: []string{"--json", "--doctor"}, expected: []string{"--doctor"}},
		{arguments: []string{"--doctor", "--json"}, expected: []string{"--doctor"}},
		{arguments: []string{"ps", "--json"}, expected: []string{"ps"}},
		{arguments: []string{"--completion", "bash", "--json"}, expected: []string{"--completion", "bash"}},
		{arguments: []string{"--json"}, expected: []string{}},
	}
	for _, test := range tests {
		invocation, err := parseCLIInvocation(test.arguments)
		if err != nil {
			t.Fatalf("%v: %v", test.arguments, err)
		}
		if !invocation.jsonOutput || strings.Join(invocation.args, "\x00") != strings.Join(test.expected, "\x00") {
			t.Fatalf("%v: unexpected invocation %#v", test.arguments, invocation)
		}
	}
	if _, err := parseCLIInvocation([]string{"--json", "--json"}); err == nil {
		t.Fatal("duplicate --json was accepted")
	}
	if _, err := parseCLIInvocation([]string{"--status=json"}); err == nil {
		t.Fatal("removed --status=json spelling was accepted")
	}
}

func TestEveryPublicCommandDocumentsJSONOutput(t *testing.T) {
	document := helpDocument()
	if len(document.Commands) == 0 {
		t.Fatal("command index is empty")
	}
	for _, command := range document.Commands {
		found := false
		for _, option := range command.Options {
			if option.Syntax == "--json" {
				found = true
				break
			}
		}
		if !found || command.JSONOutput == "" {
			t.Fatalf("command %q does not fully document JSON output", command.Name)
		}
	}
}

func TestPublicCommandDocumentationSurfacesStayIndexed(t *testing.T) {
	wiki, err := os.ReadFile(filepath.Join("..", "..", "wiki", "Command-Reference.md"))
	if err != nil {
		t.Fatal(err)
	}
	manual, err := os.ReadFile(filepath.Join("..", "..", "docs", "kmonad-device-manager.1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range commandHelp {
		if !bytes.Contains(wiki, []byte(strings.ReplaceAll(command.Invocation, "|", `\|`))) {
			t.Errorf("GitHub Wiki command index is missing invocation %q", command.Invocation)
		}
		manualSection := ".SS " + strings.ToUpper(command.Name)
		if !bytes.Contains(manual, []byte(manualSection)) {
			t.Errorf("man page is missing section %q", manualSection)
		}
	}
	for name, data := range map[string][]byte{"GitHub Wiki": wiki, "man page": manual} {
		if !bytes.Contains(data, []byte("events subscribe --after 42 --server srv_0123")) {
			t.Errorf("%s is missing the complete replay cursor example", name)
		}
		if !bytes.Contains(data, []byte("config adopt cfg_0123 12345")) {
			t.Errorf("%s is missing the revision-bound adoption example", name)
		}
		if !bytes.Contains(data, []byte("scope:all")) || !bytes.Contains(data, []byte("scope:product:NAME")) {
			t.Errorf("%s is missing explicit shared capture targets", name)
		}
		if !bytes.Contains(data, []byte("macOS and Windows, experimental read-only")) {
			t.Errorf("%s is missing standalone desktop inventory limits", name)
		}
		if !bytes.Contains(data, []byte("devices --tree --json")) {
			t.Errorf("%s is missing the device tree example", name)
		}
		if !bytes.Contains(data, []byte("--json")) {
			t.Errorf("%s does not document --json", name)
		}
	}
}

func TestManagerAPIV1ContractDefinesCoreSafetyRequirements(t *testing.T) {
	contract, err := os.ReadFile(filepath.Join("..", "..", "wiki", "Manager-API-v1.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, requirement := range []string{
		"# Manager API v1",
		"`session.hello`",
		"`snapshot.get`",
		"`events.subscribe`",
		"`idempotency_key`",
		"`expected_revision`",
		"`stale_revision`",
		"Unix peer credentials",
		"api.sock",
		"The manager must build, start, reconcile, supervise, recover, and stop",
		"must not block reconciliation",
		"Breaking changes to this contract or its implementation are acceptable",
		"established systemd service behavior",
		"## Stable domain schema",
		"### ValidationResult",
		"### Diagnostic",
		"### Capability",
		"### Operation",
		"### Event",
		"runtime_pending_update_rejected",
		"reason_code",
	} {
		if !bytes.Contains(contract, []byte(requirement)) {
			t.Errorf("Manager API v1 contract is missing %q", requirement)
		}
	}
}

func TestDomainTypesKeepMachineStateSeparateFromDisplayText(t *testing.T) {
	retryAt := time.Date(2026, time.September, 22, 12, 0, 0, 0, time.UTC)
	configuration := Configuration{
		ID: "cfg_01J", Name: "Laptop keyboard", Ownership: ConfigurationManaged,
		Enabled: true, DeviceID: "dev_01J", DesiredRevision: 7, ActiveRevision: 6,
		Runtime: RuntimeState{
			Phase: RuntimeRunning, ReasonCode: ReasonRuntimePendingUpdateRejected,
			Reason: "display text", Connected: true, Healthy: true, RetryAt: &retryAt, FailureCount: 1,
		},
	}
	data, err := json.Marshal(configuration)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"\"phase\":\"running\"", "\"reason_code\":\"runtime_pending_update_rejected\"", "\"reason\":\"display text\"", "\"retry_at\":"} {
		if !bytes.Contains(data, []byte(field)) {
			t.Errorf("domain JSON is missing %s: %s", field, data)
		}
	}
	if bytes.Contains(data, []byte("/dev/")) || bytes.Contains(data, []byte("process_id")) {
		t.Fatalf("public domain JSON leaked a platform locator: %s", data)
	}
}

func TestSnapshotOrdersOperationsAndKeepsStateRevisionWhenUnchanged(t *testing.T) {
	base := time.Date(2026, time.September, 23, 12, 0, 0, 0, time.UTC)
	m := &manager{operations: map[string]Operation{
		"op_b": {ID: "op_b", UpdatedAt: base.Add(time.Second)},
		"op_a": {ID: "op_a", UpdatedAt: base},
	}}
	first := m.snapshot()
	second := m.snapshot()
	if first.StateRevision == 0 || second.StateRevision != first.StateRevision || second.EventCursor != first.EventCursor || len(first.Operations) != 2 || first.Operations[0].ID != "op_a" || first.Operations[1].ID != "op_b" {
		t.Fatalf("snapshot is not stable and ordered: first=%#v second=%#v", first, second)
	}
	if !first.Health.Healthy || first.Health.ReasonCode != ReasonManagerStarting || first.Health.ReconcileCount != 0 {
		t.Fatalf("snapshot did not expose manager health: %#v", first.Health)
	}
}

func TestReconcileKeepsStateRevisionWhenUnchanged(t *testing.T) {
	previous := listKeyboards
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	t.Cleanup(func() { listKeyboards = previous })
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	m.markProgress()
	m.reconcile(time.Now())
	revision, eventID := m.stateRevision, m.nextEventID
	if revision == 0 {
		t.Fatal("initial reconciliation did not publish diagnostics")
	}
	for range 5 {
		m.reconcile(time.Now())
		m.markProgress()
		// Health bookkeeping must not leak into the health diagnostic.
		m.failures.Add(1)
		m.statusFailures.Add(1)
		m.metricsServerUp.Store(true)
		snapshot := m.snapshot()
		if m.stateRevision != revision || m.nextEventID != eventID || snapshot.StateRevision != revision || m.publicStateRevision.Load() != revision {
			t.Fatalf("idle reconciliation or health bookkeeping published a transition: revision=%d event_id=%d, want %d %d", m.stateRevision, m.nextEventID, revision, eventID)
		}
	}
}

func TestReconcilePublishesRealStateTransition(t *testing.T) {
	previous := listKeyboards
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	t.Cleanup(func() { listKeyboards = previous })
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	m.markProgress()
	m.reconcile(time.Now())
	revision, eventID := m.stateRevision, m.nextEventID
	m.operations = map[string]Operation{"op_test": {
		ID: "op_test", State: OperationSucceeded, ReasonCode: ReasonOperationSucceeded,
		Resource: ResourceRef{Kind: ResourceDevice, ID: "dev_test"},
	}}
	m.reconcile(time.Now())
	events := m.eventList()
	last := events[len(events)-1]
	if m.stateRevision != revision+1 || m.nextEventID != eventID+1 || last.StateRevision != m.stateRevision || last.Type != EventOperationChanged {
		t.Fatalf("real transition did not advance revision and event together: revision=%d event_id=%d last=%#v", m.stateRevision, m.nextEventID, last)
	}
}

func TestKMonadAvailabilityPublishesDiagnosticTransition(t *testing.T) {
	previous := listKeyboards
	listKeyboards = func() ([]platform.KeyboardDevice, error) { return nil, nil }
	t.Cleanup(func() { listKeyboards = previous })
	command := fakeKMonad(t)
	m := testManager(t, t.TempDir(), command)
	m.markProgress()
	now := time.Now()
	m.reconcile(now)
	revision, eventID := m.stateRevision, m.nextEventID
	if !m.kmonad.Available {
		t.Fatal("fake KMonad was not available")
	}
	if err := os.Remove(command); err != nil {
		t.Fatal(err)
	}
	m.reconcile(now.Add(kmonadAvailabilityCheckInterval))
	events := m.eventList()
	last := events[len(events)-1]
	if m.kmonad.Available || m.stateRevision != revision+1 || m.nextEventID != eventID+1 || last.StateRevision != m.stateRevision || last.Type != EventDiagnosticChanged || last.Resource.ID != "manager.kmonad" || last.ReasonCode != ReasonDependencyUnavailable {
		t.Fatalf("KMonad availability change was not published: info=%#v last=%#v", m.kmonad, last)
	}
}

func TestConfigurationMetadataChangesPublishEvents(t *testing.T) {
	for _, field := range []string{"name", "content_revision"} {
		t.Run(field, func(t *testing.T) {
			configuration := Configuration{ID: "cfg_test", Name: "Keyboard", Ownership: ConfigurationExternal, ContentRevision: 1}
			before := publicState{configurations: map[string]Configuration{configuration.ID: configuration}}
			if field == "name" {
				configuration.Name = "Renamed keyboard"
			} else {
				configuration.ContentRevision++
			}
			after := publicState{configurations: map[string]Configuration{configuration.ID: configuration}}
			m := &manager{}
			m.publishStateChangesBetween(before, after)
			if len(m.events) != 1 || m.events[0].Type != EventConfigurationChanged || m.stateRevision != 1 {
				t.Fatalf("configuration %s change was not published: %#v", field, m.events)
			}
		})
	}
}

func TestEventHistoryRequiresResynchronizationAfterRetention(t *testing.T) {
	m := &manager{}
	for index := 0; index <= maxRetainedEvents; index++ {
		m.publishEvent(EventOperationChanged, ResourceRef{Kind: ResourceOperation, ID: strconv.Itoa(index)}, ReasonOperationSucceeded, map[string]any{})
	}
	subscription := m.subscribeEvents(eventsSubscribeParams{AfterEventID: new(uint64)})
	if !subscription.ResyncNeeded || subscription.ResyncEvent.Type != EventManagerResyncRequired || subscription.ResyncEvent.ReasonCode != ReasonManagerResyncRequired {
		t.Fatalf("expired event history did not require a fresh snapshot: %#v", subscription)
	}
}

func TestManagerCoreDoesNotContainPlatformPrimitives(t *testing.T) {
	files := []string{
		"adopt.go", "api_client.go", "api_transport.go", "apply.go", "commands.go", "configurations.go", "devices.go", "diagnostics.go", "domain.go", "events.go", "identify.go", "kmonad.go", "lifecycle.go", "managed_store.go", "manager_info.go", "render.go", "service.go", "settings.go", "snapshot.go", "state.go", "process.go", "supervisor.go", "validation.go", "validation_api.go",
		"runtime.go", "doctor.go", "status.go",
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, primitive := range []string{
			"syscall", "golang.org/x/sys/unix", "/proc", "/dev/uinput",
			"NOTIFY_SOCKET", "WATCHDOG_USEC", "os/user", "os/exec", "exec.", "DialUnix", "SysProcAttr",
			"/sys/module/uinput",
		} {
			if bytes.Contains(data, []byte(primitive)) {
				t.Errorf("%s contains platform primitive %q; use internal/platform", name, primitive)
			}
		}
	}
}

func TestAPITransportDoesNotAccessManagerStateDirectly(t *testing.T) {
	data, err := os.ReadFile("api_transport.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, directAccess := range []string{".states", ".duplicates", ".watchPaths"} {
		if bytes.Contains(data, []byte(directAccess)) {
			t.Errorf("API transport accesses manager state directly through %q", directAccess)
		}
	}
}

func TestExecutableIsThinManagerBootstrap(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "cmd", "kmonad-device-manager", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"manager.Run", "signal.NotifyContext", "platform.Default"} {
		if !bytes.Contains(data, []byte(required)) {
			t.Errorf("executable bootstrap is missing %q", required)
		}
	}
}

func TestHelpVersionAndCompletionJSON(t *testing.T) {
	var output bytes.Buffer
	if err := writeHelp(&output, true); err != nil {
		t.Fatal(err)
	}
	var help cliHelpDocument
	if err := json.Unmarshal(output.Bytes(), &help); err != nil || help.Program != "kmonad-device-manager" || len(help.Commands) != len(commandHelp) {
		t.Fatalf("unexpected JSON help: %s, %v", output.String(), err)
	}

	output.Reset()
	if err := writeVersion(&output, true); err != nil {
		t.Fatal(err)
	}
	var versionOutput map[string]string
	if err := json.Unmarshal(output.Bytes(), &versionOutput); err != nil || versionOutput["version"] != version {
		t.Fatalf("unexpected JSON version: %s, %v", output.String(), err)
	}

	output.Reset()
	if err := writeCompletion(&output, "bash", "complete-definition", true); err != nil {
		t.Fatal(err)
	}
	var completionOutput map[string]string
	if err := json.Unmarshal(output.Bytes(), &completionOutput); err != nil || completionOutput["shell"] != "bash" || completionOutput["completion"] != "complete-definition" {
		t.Fatalf("unexpected JSON completion: %s, %v", output.String(), err)
	}
}

func TestDoctorJSONIsStructuredAndUncolored(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("KMONAD_DOCTOR_COLOR", "always")
	s := settings{
		configDir:          filepath.Join(t.TempDir(), "missing"),
		kmonadCommand:      "definitely-missing-kmonad",
		pollIntervalRaw:    "2",
		stopTimeoutRaw:     "5",
		dryRunTimeoutRaw:   "30",
		watchdogTimeoutRaw: "60",
		maxConfigsRaw:      "128",
		maxConfigBytesRaw:  "1048576",
		pollInterval:       2 * time.Second,
		stopTimeout:        5 * time.Second,
		dryRunTimeout:      30 * time.Second,
		watchdogTimeout:    60 * time.Second,
		maxConfigs:         128,
		maxConfigBytes:     defaultMaxConfigBytes,
	}
	output := captureStdout(t, func() { _ = doctor(s, true) })
	var report doctorReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("doctor did not emit JSON: %q: %v", output, err)
	}
	if report.Command != "doctor" || report.Healthy || report.Failures == 0 || len(report.Checks) == 0 {
		t.Fatalf("unexpected doctor report: %#v", report)
	}
	if strings.Contains(output, "\033[") {
		t.Fatalf("JSON doctor output contains ANSI color: %q", output)
	}
	for _, diagnostic := range report.Checks {
		if diagnostic.ID == "" || diagnostic.Severity == "" || diagnostic.ReasonCode == "" || diagnostic.Summary == "" || diagnostic.Remediation == "" {
			t.Fatalf("doctor check is not a complete diagnostic: %#v", diagnostic)
		}
	}
}

func TestUnsupportedPlatformReportsDiagnosticAndStructuredCLIErrors(t *testing.T) {
	useUnsupportedPlatform(t)
	s := settings{configDir: t.TempDir()}
	output := captureStdout(t, func() {
		if code := doctor(s, true); code != 1 {
			t.Fatalf("unsupported platform doctor exit code = %d, want 1", code)
		}
	})
	var report doctorReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("unmarshal doctor report: %v", err)
	}
	if len(report.Checks) != 1 || report.Checks[0].ReasonCode != ReasonPlatformUnsupported || !strings.Contains(report.Checks[0].Summary, "linux/linux-evdev") {
		t.Fatalf("unexpected unsupported platform diagnostics: %#v", report.Checks)
	}

	output = captureStderr(t, func() {
		if code := Run(context.Background(), []string{"devices", "--json"}, "test"); code != 2 {
			t.Fatalf("unsupported platform CLI exit code = %d, want 2", code)
		}
	})
	var response struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(output), &response); err != nil || response.Error.Code != "unsupported_platform" {
		t.Fatalf("unexpected unsupported platform CLI response %q: %v", output, err)
	}
}

func TestPublicDiagnosticsAreStableAndPublishChanges(t *testing.T) {
	m := &manager{devices: map[string]Device{
		"dev_opaque": {ID: "dev_opaque", Availability: DeviceConnected, ReasonCode: ReasonDeviceConnected, Reason: "keyboard is connected"},
	}}
	first := m.publicDiagnostics()
	second := m.publicDiagnostics()
	if len(first) != 3 || !reflect.DeepEqual(first, second) || first[0].ID != "device.dev_opaque.availability" || first[0].Severity != DiagnosticOK || first[1].ID != "manager.health" || first[1].Severity != DiagnosticTemporary || first[2].ID != "manager.kmonad" || first[2].Severity != DiagnosticError {
		t.Fatalf("public diagnostics were not stable and complete: %#v %#v", first, second)
	}
	before := m.capturePublicState()
	device := m.devices["dev_opaque"]
	device.Availability, device.ReasonCode, device.Reason = DeviceDisconnected, ReasonDeviceDisconnected, "keyboard is disconnected"
	m.devices[device.ID] = device
	m.publishStateChanges(before)
	if len(m.events) != 2 || m.events[1].Type != EventDiagnosticChanged || m.events[1].Resource.ID != "device.dev_opaque.availability" || m.events[1].ReasonCode != ReasonDeviceDisconnected {
		t.Fatalf("diagnostic transition was not published: %#v", m.events)
	}
	before = m.capturePublicState()
	delete(m.devices, "dev_opaque")
	m.publishStateChanges(before)
	if len(m.events) != 3 || m.events[2].Type != EventDiagnosticChanged || m.events[2].ReasonCode != ReasonDiagnosticResolved {
		t.Fatalf("diagnostic resolution was not published: %#v", m.events)
	}
}

func TestKMonadVersionCompatibilityAndRuntimeAvailability(t *testing.T) {
	for output, compatibility := range map[string]KMonadCompatibility{
		"KMonad 0.4.0":         KMonadCompatibilityCompatible,
		"kmonad version 1.0.0": KMonadCompatibilityCompatible,
		"KMonad 0.3.9":         KMonadCompatibilityIncompatible,
		"unknown":              KMonadCompatibilityUnknown,
	} {
		if info := kmonadInfoFromVersion(output); info.Compatibility != compatibility {
			t.Fatalf("KMonad version %q had compatibility %#v, want %q", output, info, compatibility)
		}
	}
	m := &manager{kmonadCommand: "definitely-missing-kmonad", kmonad: KMonadInfo{Available: true, Compatibility: KMonadCompatibilityCompatible, ReasonCode: ReasonKMonadCompatible}}
	m.refreshKMonadAvailability(time.Now())
	if m.kmonad.Available || m.kmonad.Compatibility != KMonadCompatibilityUnavailable || kmonadDiagnostic(m.kmonad).Severity != DiagnosticError {
		t.Fatalf("runtime KMonad dependency regression was not diagnosed: %#v", m.kmonad)
	}
}

func TestManagerCapabilitiesAndLimitationsAreCompleteAndTruthful(t *testing.T) {
	capabilities := managerCapabilities()
	if len(capabilities) != 14 {
		t.Fatalf("unexpected capability count: %#v", capabilities)
	}
	for _, capability := range capabilities {
		if !capability.Available || capability.ReasonCode != ReasonCapabilityAvailable || capability.Reason == "" {
			t.Fatalf("Linux capability is not truthfully available: %#v", capability)
		}
	}
	for _, capability := range managerCapabilitiesFor(false, host.Features()) {
		if capability.Available || capability.ReasonCode != ReasonPlatformUnsupported {
			t.Fatalf("unsupported-platform capability was advertised: %#v", capability)
		}
	}
	limitations := managerLimitations()
	if len(limitations) != 4 {
		t.Fatalf("unexpected feature limitations: %#v", limitations)
	}
	for _, limitation := range limitations {
		if limitation.ID == "" || limitation.ReasonCode == "" || limitation.Summary == "" || limitation.Remediation == "" || strings.Contains(limitation.Summary, "/") {
			t.Fatalf("invalid public feature limitation: %#v", limitation)
		}
	}
}

func TestLoadSettingsReadsEnvironment(t *testing.T) {
	t.Setenv("KMONAD_CONFIG_DIR", "/tmp/kmonad")
	t.Setenv("KMONAD_COMMAND", "kmonad-test")
	t.Setenv("KMONAD_POLL_INTERVAL", "3")
	t.Setenv("KMONAD_STOP_TIMEOUT", "4")
	t.Setenv("KMONAD_DRY_RUN_TIMEOUT", "5")
	t.Setenv("KMONAD_WATCHDOG_TIMEOUT", "6")
	t.Setenv("KMONAD_MAX_CONFIGS", "7")
	t.Setenv("KMONAD_MAX_CONFIG_BYTES", "2048")
	t.Setenv("KMONAD_METRICS_ADDR", "127.0.0.1:9090")
	t.Setenv("KMONAD_CGROUP_ROOT", "/tmp/cgroup")
	t.Setenv("KMONAD_PROCESS_MEMORY_MAX", "64M")
	t.Setenv("KMONAD_PROCESS_CPU_MAX", "50%")
	s := loadSettings()
	if s.configDir != "/tmp/kmonad" || s.kmonadCommand != "kmonad-test" || s.pollInterval != 3*time.Second || s.stopTimeout != 4*time.Second || s.dryRunTimeout != 5*time.Second || s.watchdogTimeout != 6*time.Second || s.maxConfigs != 7 || s.maxConfigBytes != 2048 || s.metricsAddr != "127.0.0.1:9090" || s.resourcePolicy == nil {
		t.Fatalf("unexpected settings: %#v", s)
	}
}

func TestValidateSettingsRejectsInvalidValues(t *testing.T) {
	valid := settings{pollInterval: time.Second, stopTimeout: time.Second, dryRunTimeout: time.Second, watchdogTimeout: time.Second, maxConfigs: 1, maxConfigBytes: 1}
	if err := validateSettings(valid); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}
	for _, field := range []string{"poll", "stop", "dry-run", "watchdog", "configs", "config-bytes"} {
		s := valid
		switch field {
		case "poll":
			s.pollInterval = 0
		case "stop":
			s.stopTimeout = 0
		case "dry-run":
			s.dryRunTimeout = 0
		case "watchdog":
			s.watchdogTimeout = 0
		case "configs":
			s.maxConfigs = 0
		case "config-bytes":
			s.maxConfigBytes = 0
		}
		if err := validateSettings(s); err == nil {
			t.Fatalf("%s setting was accepted", field)
		}
	}
}

func TestRetryDelayUsesBoundedJitter(t *testing.T) {
	previous := retryJitter
	defer func() { retryJitter = previous }()

	retryJitter = func(max time.Duration) time.Duration { return 0 }
	minimum := retryDelay(1)
	retryJitter = func(max time.Duration) time.Duration { return max }
	maximum := retryDelay(1)
	base := 2 * time.Second
	if minimum < base-base/8 || maximum > base+base/8 || minimum >= maximum {
		t.Fatalf("retry jitter escaped bounds: minimum=%s maximum=%s", minimum, maximum)
	}
	if retryDelay(6) < 45*time.Second || retryDelay(6) > 75*time.Second {
		t.Fatal("maximum backoff jitter escaped its bounds")
	}
}

func TestReadConfigRejectsOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.kbd")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readConfigWithLimit(path, 5); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size-limit error, got %v", err)
	}
}

func TestValidateSettingsRestrictsMetricsToLoopback(t *testing.T) {
	valid := settings{pollInterval: time.Second, stopTimeout: time.Second, dryRunTimeout: time.Second, watchdogTimeout: time.Second, maxConfigs: 1, maxConfigBytes: 1}
	for _, address := range []string{"127.0.0.1:9090", "[::1]:9090", "localhost:9090"} {
		valid.metricsAddr = address
		if err := validateSettings(valid); err != nil {
			t.Fatalf("loopback metrics address %q rejected: %v", address, err)
		}
	}
	valid.metricsAddr = ":9090"
	if err := validateSettings(valid); err == nil {
		t.Fatal("wildcard metrics address was accepted without opt-in")
	}
	valid.metricsAllowRemote = true
	if err := validateSettings(valid); err != nil {
		t.Fatalf("explicit remote metrics opt-in rejected: %v", err)
	}
}

func TestRuntimeDirUsesEnvironment(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/runtime")
	path, err := runtimeDir()
	if err != nil || path != "/tmp/runtime" {
		t.Fatalf("unexpected runtime directory: %q, %v", path, err)
	}
}

func TestShowStatusJSONVerifiesManagerIdentity(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	command := exec.Command("bash", "-c", "exec -a kmonad-device-manager sleep 10")
	host.ConfigureChild(command)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		signalProcessID(command.Process.Pid, platform.SignalKill)
		_ = command.Wait()
	})
	pid := command.Process.Pid
	waitFor(t, func() bool {
		return strings.HasPrefix(processCommandLine(pid), "kmonad-device-manager\x00") && processStartTime(pid) != 0
	})
	status := statusFile{PID: pid, ProcessStart: processStartTime(pid), UpdatedAt: time.Now(), ConfigDir: "/tmp/kmonad"}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	output := captureStdout(t, func() {
		if code := showStatus(true); code != 0 {
			t.Fatalf("unexpected status exit code: %d", code)
		}
	})
	var actual statusFile
	if err := json.Unmarshal([]byte(output), &actual); err != nil || actual.PID != pid || actual.ProcessStart != status.ProcessStart {
		t.Fatalf("unexpected JSON status: %q, %v", output, err)
	}
	status.ProcessStart++
	data, err = json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "status.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := showStatus(false); code != 3 {
		t.Fatalf("stale manager identity returned %d", code)
	}
}

func captureStdout(t *testing.T, run func()) string {
	t.Helper()
	previous := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	t.Cleanup(func() { os.Stdout = previous })
	run()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func captureStderr(t *testing.T, run func()) string {
	t.Helper()
	previous := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer
	t.Cleanup(func() { os.Stderr = previous })
	run()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDryRunTimesOut(t *testing.T) {
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then sleep 10; fi`)
	m := testManager(t, t.TempDir(), command)
	m.dryRunTimeout = 20 * time.Millisecond
	started := time.Now()
	err := m.dryRun("config.kbd")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected dry-run timeout, got %v", err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("dry-run timeout took too long")
	}
}

func TestDryRunTimeoutKillsDescendants(t *testing.T) {
	childPath := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("KMONAD_CHILD_PID_FILE", childPath)
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then
  (trap '' TERM; while :; do sleep 1; done) &
  echo $! > "$KMONAD_CHILD_PID_FILE"
  while :; do sleep 1; done
fi`)
	m := testManager(t, t.TempDir(), command)
	m.dryRunTimeout = 20 * time.Millisecond
	if err := m.dryRun("config.kbd"); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected dry-run timeout, got %v", err)
	}
	data, err := os.ReadFile(childPath)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !pidExists(childPID) })
}

func TestValidationHelper(t *testing.T) {
	if os.Getenv("KMONAD_VALIDATION_HELPER") != "1" {
		return
	}
	m := &manager{
		kmonadCommand: os.Getenv("KMONAD_VALIDATION_COMMAND"),
		dryRunTimeout: 10 * time.Second,
	}
	_ = m.dryRun(os.Getenv("KMONAD_VALIDATION_CONFIG"))
}

func TestManagerTerminationDuringValidationStopsDryRun(t *testing.T) {
	childPath := filepath.Join(t.TempDir(), "validation.pid")
	t.Setenv("KMONAD_VALIDATION_PID_FILE", childPath)
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then
  echo $$ > "$KMONAD_VALIDATION_PID_FILE"
  while :; do :; done
fi`)
	helper := exec.Command(os.Args[0], "-test.run=TestValidationHelper", "-test.v")
	helper.Env = append(os.Environ(),
		"KMONAD_VALIDATION_HELPER=1",
		"KMONAD_VALIDATION_COMMAND="+command,
		"KMONAD_VALIDATION_CONFIG="+filepath.Join(t.TempDir(), "validation.kbd"),
	)
	host.ConfigureChild(helper)
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if helper.ProcessState == nil || !helper.ProcessState.Exited() {
			_ = helper.Process.Kill()
		}
		_ = helper.Wait()
	})
	waitFor(t, func() bool {
		_, err := os.Stat(childPath)
		return err == nil
	})
	data, err := os.ReadFile(childPath)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = helper.Wait()
	waitFor(t, func() bool { return !pidExists(childPID) })
}

func TestStopProcessKillsTERMResistantProcessGroup(t *testing.T) {
	command := scriptCommand(t, `trap '' TERM INT; while :; do sleep 1; done`)
	m := testManager(t, t.TempDir(), command)
	config := filepath.Join(m.configDir, "stubborn.kbd")
	cmd := exec.Command(command, config)
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	process := &processState{pid: cmd.Process.Pid, done: make(chan struct{}), info: platform.ProcessInfo{StartTick: processStartTime(cmd.Process.Pid)}}
	state := &configState{phase: phaseRunning, process: process}
	waitFor(t, func() bool { return processCommandLine(cmd.Process.Pid) != "" })
	if !m.ownsProcess(config, process) {
		t.Fatalf("expected test process to be owned: start=%d current=%d cmdline=%q", process.info.StartTick, processStartTime(cmd.Process.Pid), processCommandLine(cmd.Process.Pid))
	}
	go func() { _ = cmd.Wait(); close(process.done) }()
	m.stopProcess(config, state, time.Now().Add(20*time.Millisecond))
	if pidExists(cmd.Process.Pid) {
		t.Fatal("TERM-resistant process group was not killed")
	}
}

func TestStopProcessRefusesReplacedProcessIdentity(t *testing.T) {
	command := scriptCommand(t, `trap '' TERM INT; while :; do sleep 1; done`)
	m := testManager(t, t.TempDir(), command)
	config := filepath.Join(m.configDir, "replaced.kbd")
	cmd := exec.Command(command, config)
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		signalProcessID(cmd.Process.Pid, platform.SignalKill)
		_ = cmd.Wait()
	})
	process := newProcessState(testChildProcess{command: cmd})
	process.info.StartTick++
	state := &configState{phase: phaseRunning, process: process}
	m.stopProcess(config, state, time.Now().Add(20*time.Millisecond))
	if !pidExists(cmd.Process.Pid) {
		t.Fatal("identity mismatch caused the replacement process to be signaled")
	}
	signalProcessID(cmd.Process.Pid, platform.SignalKill)
	_ = cmd.Wait()
}

func TestStopAllUsesOneGlobalDeadline(t *testing.T) {
	command := scriptCommand(t, `trap '' TERM INT; while :; do sleep 1; done`)
	m := testManager(t, t.TempDir(), command)
	m.stopTimeout = 50 * time.Millisecond
	for _, name := range []string{"one.kbd", "two.kbd"} {
		config := filepath.Join(m.configDir, name)
		cmd := exec.Command(command, config)
		host.ConfigureChild(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		process := &processState{pid: cmd.Process.Pid, done: make(chan struct{}), info: platform.ProcessInfo{StartTick: processStartTime(cmd.Process.Pid)}}
		state := &configState{phase: phaseRunning, process: process}
		m.states[config] = state
		go func() {
			_ = cmd.Wait()
			close(process.done)
		}()
	}
	started := time.Now()
	m.stopAll(started.Add(m.stopTimeout))
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("stopAll exceeded shared deadline: %s", elapsed)
	}
	if len(m.states) != 0 {
		t.Fatalf("stopAll left states behind: %#v", m.states)
	}
}

func TestExitedProcessKillsDescendants(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "descendant.kbd")
	writeKBD(t, config, "/dev/null")
	childPath := filepath.Join(root, "child.pid")
	t.Setenv("KMONAD_CHILD_PID_FILE", childPath)
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then exit 0; fi
(trap '' TERM; while :; do sleep 1; done) &
echo $! > "$KMONAD_CHILD_PID_FILE"
exit 1`)
	m := testManager(t, root, command)
	m.reconcile(time.Now())
	state := m.states[config]
	if state == nil || state.process == nil {
		t.Fatal("expected descendant test process to start")
	}
	waitFor(t, func() bool { return !processStillRunning(state.process) })
	data, err := os.ReadFile(childPath)
	if err != nil {
		t.Fatal(err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	m.reconcile(time.Now())
	waitFor(t, func() bool { return !pidExists(childPID) })
}

func TestConfigurationStateMachineReachesRunning(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())
	if state := m.states[config]; state == nil || state.phase != phaseRunning {
		t.Fatalf("expected running phase, got %#v", state)
	}
}

func TestStateMachineRejectsInvalidTransition(t *testing.T) {
	state := &configState{phase: phaseRunning}
	if transitionPhase(state, phaseValidating) {
		t.Fatal("running configuration must not transition directly to validating")
	}
	if state.phase != phaseRunning {
		t.Fatalf("invalid transition changed phase to %q", state.phase)
	}
}

func TestReconcileStopsProcessAfterPermissionChange(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	state := &configState{phase: phaseRunning}
	m.states[config] = state
	if err := os.Chmod(config, 0o666); err != nil {
		t.Fatal(err)
	}
	m.reconcile(time.Now())
	if _, ok := m.states[config]; ok {
		t.Fatal("permission change should stop and remove the configuration state")
	}
}

func TestRunFallsBackWhenWatcherInitializationFails(t *testing.T) {
	previous := newWatcher
	newWatcher = func() (*fsnotify.Watcher, error) { return nil, errors.New("injected watcher failure") }
	defer func() { newWatcher = previous }()
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	m.run(ctx, time.Millisecond)
}

func TestMetricsExposeCounters(t *testing.T) {
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	m.reconciles.Store(3)
	m.starts.Store(2)
	m.failures.Store(1)
	m.metricsServerUp.Store(true)
	m.metricsFailures.Store(2)
	m.statusFailures.Store(4)
	m.publicStateRevision.Store(9)
	m.publicEvents[publicEventMetricConfigurationRuntimeChanged].Store(5)
	record := httptest.NewRecorder()
	metricsHandler(m)(record, httptest.NewRequest("GET", "/metrics", nil))
	body := record.Body.String()
	for _, metric := range []string{
		"kmonad_manager_reconciles_total 3",
		"kmonad_manager_process_starts_total 2",
		"kmonad_manager_failures_total 1",
		"kmonad_manager_metrics_server_up 1",
		"kmonad_manager_metrics_server_failures_total 2",
		"kmonad_manager_status_write_failures_total 4",
		"kmonad_manager_public_state_revision 9",
		"kmonad_manager_public_events_total{event_type=\"configuration.runtime_changed\"} 5",
		"# TYPE kmonad_manager_public_events_total counter",
	} {
		if !strings.Contains(body, metric) {
			t.Fatalf("missing metric %q in %s", metric, body)
		}
	}
}

func TestPublicTransitionsEmitSanitizedStructuredLogs(t *testing.T) {
	previousOutput := logOutput
	logOutput = new(bytes.Buffer)
	defer func() { logOutput = previousOutput }()
	t.Setenv("KMONAD_LOG_FORMAT", "json")
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	m.publishEvent(EventConfigurationRuntimeChanged, ResourceRef{Kind: ResourceConfiguration, ID: "cfg_opaque"}, ReasonRuntimeRunning, map[string]any{"path": "/not-public"})
	if m.publicEvents[publicEventMetricConfigurationRuntimeChanged].Load() != 1 {
		t.Fatal("public transition did not increment its Prometheus counter")
	}
	data := logOutput.(*bytes.Buffer).Bytes()
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("could not decode structured transition log: %v: %s", err, data)
	}
	if record["event"] != "manager_transition" || record["event_type"] != string(EventConfigurationRuntimeChanged) || record["resource_id"] != "cfg_opaque" || record["reason_code"] != string(ReasonRuntimeRunning) || bytes.Contains(data, []byte("/not-public")) {
		t.Fatalf("transition log did not use the sanitized public envelope: %s", data)
	}
}

func TestMetricsServerUsesBoundedHTTPSettings(t *testing.T) {
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	server, err := startMetricsServer(m, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if !m.metricsServerUp.Load() {
		t.Fatal("metrics server was not marked up")
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	if server.ReadHeaderTimeout != 5*time.Second || server.IdleTimeout != 30*time.Second || server.MaxHeaderBytes != 8<<10 {
		t.Fatalf("unexpected metrics server limits: %#v", server)
	}
}

func TestMetricsServerBindFailureIsCounted(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	if _, err := startMetricsServer(m, listener.Addr().String()); err == nil {
		t.Fatal("metrics server unexpectedly bound an occupied address")
	}
	if m.metricsFailures.Load() != 1 {
		t.Fatalf("expected one metrics failure, got %d", m.metricsFailures.Load())
	}
}

func TestRestoreBackoffFromStatus(t *testing.T) {
	m := testManager(t, "/tmp/kmonad-config", fakeKMonad(t))
	when := time.Now().Add(time.Minute).Truncate(time.Second)
	m.restoreBackoff(&statusFile{Configurations: []statusConfig{{
		Name:                   "keyboard.kbd",
		Failures:               3,
		RetryAfter:             when,
		FailureReason:          "validation failed",
		LastKnownGoodSignature: "known-good",
	}}})
	state := m.states[filepath.Join(m.configDir, "keyboard.kbd")]
	if state == nil || state.failures != 3 || !state.retryAfter.Equal(when) || state.failureReason != "validation failed" || state.lastKnownGoodSignature != "known-good" || state.phase != phaseFailed {
		t.Fatalf("backoff was not restored: %#v", state)
	}
}

func TestRecoveryContextIsPersistedWithStatus(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	m.statusPath = filepath.Join(root, "status.json")
	m.states[config] = &configState{
		phase:                  phaseFailed,
		failures:               2,
		failureReason:          "validation failed: syntax error",
		lastKnownGoodSignature: "abc123",
		retryAfter:             time.Now().Add(time.Minute),
	}
	m.writeStatus()
	status := readStatusFile(m.statusPath)
	if status == nil || len(status.Configurations) != 1 {
		t.Fatalf("recovery context was not written: %#v", status)
	}
	item := status.Configurations[0]
	if item.FailureReason != "validation failed: syntax error" || item.LastKnownGoodSignature != "abc123" {
		t.Fatalf("unexpected persisted recovery context: %#v", item)
	}

	restored := testManager(t, configDir, fakeKMonad(t))
	restored.restoreBackoff(status)
	state := restored.states[config]
	if state == nil || state.failureReason != item.FailureReason || state.lastKnownGoodSignature != item.LastKnownGoodSignature {
		t.Fatalf("recovery context was not restored: %#v", state)
	}
}

func TestStatusIncludesConnectionAndHealthDetails(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	m.statusPath = filepath.Join(root, "status.json")
	m.reconcile(time.Now())
	var status *statusFile
	waitFor(t, func() bool {
		m.writeStatus()
		status = readStatusFile(m.statusPath)
		return status != nil && len(status.Configurations) == 1 && status.Configurations[0].Healthy
	})
	if status == nil || len(status.Configurations) != 1 {
		t.Fatalf("missing status details: %#v", status)
	}
	item := status.Configurations[0]
	if !item.Connected || !item.Healthy || item.State != "running" || item.Reason != "process healthy" || item.LaunchPath == "" || item.LaunchPath == config {
		t.Fatalf("unexpected status details: %#v", item)
	}
}

func TestWriteStatusCreatesDurableAtomicStatus(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, configDir, fakeKMonad(t))
	m.statusPath = filepath.Join(root, "status.json")
	m.writeStatus()
	if m.statusFailures.Load() != 0 {
		t.Fatalf("status write failed: %d", m.statusFailures.Load())
	}
	if readStatusFile(m.statusPath) == nil {
		t.Fatal("status file was not persisted")
	}
	if _, err := os.Stat(m.statusPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temporary status file remains: %v", err)
	}
}

func TestWriteStatusSurvivesMissingConfigurationDirectory(t *testing.T) {
	root := t.TempDir()
	m := testManager(t, filepath.Join(root, "missing"), fakeKMonad(t))
	m.statusPath = filepath.Join(root, "status.json")
	m.writeStatus()
	if m.statusFailures.Load() != 0 {
		t.Fatalf("missing configuration directory was treated as a write failure: %d", m.statusFailures.Load())
	}
	status := readStatusFile(m.statusPath)
	if status == nil || len(status.Configurations) != 0 {
		t.Fatalf("unexpected status for missing configuration directory: %#v", status)
	}
}

func TestWriteStatusReportsPersistenceFailures(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, configDir, fakeKMonad(t))

	m.statusPath = filepath.Join(root, "missing", "status.json")
	m.writeStatus()
	if m.statusFailures.Load() != 1 {
		t.Fatalf("expected status write failure for missing parent, got %d", m.statusFailures.Load())
	}

	m.statusPath = filepath.Join(root, "status-directory")
	if err := os.Mkdir(m.statusPath, 0o700); err != nil {
		t.Fatal(err)
	}
	m.writeStatus()
	if m.statusFailures.Load() != 2 {
		t.Fatalf("expected status rename failure, got %d", m.statusFailures.Load())
	}
	if _, err := os.Stat(m.statusPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temporary status file remains after rename failure: %v", err)
	}

	badConfig := filepath.Join(root, "config-file")
	if err := os.WriteFile(badConfig, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m.configDir = badConfig
	m.statusPath = filepath.Join(root, "status.json")
	m.writeStatus()
	if m.statusFailures.Load() != 3 {
		t.Fatalf("expected status read-directory failure, got %d", m.statusFailures.Load())
	}
}

func TestProcessOwnershipRejectsChangedIdentity(t *testing.T) {
	command := fakeKMonad(t)
	m := testManager(t, t.TempDir(), command)
	cmd := exec.Command(command, filepath.Join(m.configDir, "keyboard.kbd"))
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	process := &processState{pid: cmd.Process.Pid, info: platform.ProcessInfo{StartTick: processStartTime(cmd.Process.Pid) + 1}}
	if m.ownsProcess("keyboard.kbd", process) {
		t.Fatal("changed process identity should not be owned")
	}
	signalProcessID(cmd.Process.Pid, platform.SignalKill)
	_ = cmd.Wait()
}

func TestProcessOwnershipRejectsSubstringArguments(t *testing.T) {
	command := fakeKMonad(t)
	root := t.TempDir()
	config := filepath.Join(root, "keyboard.kbd")
	cmd := exec.Command(command, config)
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	process := &processState{pid: cmd.Process.Pid, info: platform.ProcessInfo{StartTick: processStartTime(cmd.Process.Pid)}}
	t.Cleanup(func() {
		signalProcessID(cmd.Process.Pid, platform.SignalKill)
		_ = cmd.Wait()
	})
	m := testManager(t, root, command)
	if m.ownsProcess(filepath.Join(root, "board.kbd"), process) {
		t.Fatal("a substring match must not claim a different configuration")
	}
}

func TestConfigDeletionDuringValidationDoesNotStartProcess(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	t.Setenv("KMONAD_TEST_CONFIG_PATH", config)
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then rm -f "$KMONAD_TEST_CONFIG_PATH"; fi`)
	m := testManager(t, root, command)
	state := &configState{phase: phaseDiscovered, deviceID: deviceIdentityForTest(t, "/dev/null")}
	device, signature, data, err := readConfigDataWithLimit(config, defaultMaxConfigBytes)
	if err != nil {
		t.Fatal(err)
	}
	m.startConfig(config, state, time.Now(), device, signature, data, nil)
	if state.process != nil || state.phase != phaseWaiting {
		t.Fatalf("deleted configuration was started: %#v", state)
	}
}

func TestDeviceEditDuringValidationPickedUpOnNextReconcile(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	t.Setenv("KMONAD_TEST_CONFIG_PATH", config)
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then sed -i 's#/dev/null#/dev/does-not-exist#' "$KMONAD_TEST_CONFIG_PATH"; fi`)
	m := testManager(t, root, command)
	m.reconcile(time.Now())
	if state := m.states[config]; state == nil || state.process == nil {
		t.Fatal("original validated snapshot was not launched")
	}
	m.reconcile(time.Now())
	if m.states[config] != nil {
		t.Fatal("edited configuration still running despite missing device")
	}
}

func TestConfigurationChangeDuringValidationDoesNotStartChangedFile(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	t.Setenv("KMONAD_TEST_CONFIG_PATH", config)
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then printf '(invalid\n' > "$KMONAD_TEST_CONFIG_PATH"; fi`)
	m := testManager(t, root, command)
	state := &configState{phase: phaseDiscovered, deviceID: deviceIdentityForTest(t, "/dev/null")}
	device, signature, data, err := readConfigDataWithLimit(config, defaultMaxConfigBytes)
	if err != nil {
		t.Fatal(err)
	}
	m.startConfig(config, state, time.Now(), device, signature, data, nil)
	if state.process == nil {
		t.Fatal("validated configuration did not start")
	}
	defer m.stopProcess(config, state, time.Now().Add(time.Second))
	got, err := os.ReadFile(state.process.launchPath)
	if err != nil || string(got) != string(data) {
		t.Fatalf("launched different bytes after edit: %q, %v", got, err)
	}
}

func TestConfigSnapshotRemainsImmutableAfterSourceRewrite(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "keyboard.kbd")
	original := []byte("(defcfg input (device-file \"/dev/null\"))\n")
	if err := os.WriteFile(config, original, 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := createConfigSnapshot(config, original)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = removeConfigSnapshot(snapshot) })
	if err := os.WriteFile(config, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatalf("snapshot changed with source rewrite: %q", data)
	}
	info, err := os.Stat(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("snapshot permissions are not read-only: %o", info.Mode().Perm())
	}
}

func TestStartConfigLaunchesValidatedSnapshot(t *testing.T) {
	target := t.TempDir()
	root := filepath.Join(t.TempDir(), "keyboards")
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	config := filepath.Join(root, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	if err := os.Chmod(target, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(target, 0o700) })
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ]; then
  [ "$(stat -c '%a' "$2")" = 400 ]
  exit
fi
trap 'exit 0' TERM INT
while :; do sleep 0.01; done`)
	m := testManager(t, root, command)
	state := &configState{phase: phaseDiscovered, deviceID: deviceIdentityForTest(t, "/dev/null")}
	device, signature, data, err := readConfigDataWithLimit(config, defaultMaxConfigBytes)
	if err != nil {
		t.Fatal(err)
	}
	m.startConfig(config, state, time.Now(), device, signature, data, nil)
	if state.process == nil {
		t.Fatalf("validated snapshot was not launched: %#v", state)
	}
	if !strings.HasPrefix(state.process.launchPath, runtime+"/") || !strings.HasPrefix(filepath.Base(state.process.launchPath), configSnapshotPrefix) {
		t.Fatalf("unexpected launch path: %q", state.process.launchPath)
	}
	if _, err := os.Stat(state.process.launchPath); err != nil {
		t.Fatalf("launch snapshot is unavailable: %v", err)
	}
	launchPath := state.process.launchPath
	m.stopProcess(config, state, time.Now().Add(time.Second))
	if _, err := os.Stat(launchPath); !os.IsNotExist(err) {
		t.Fatalf("launch snapshot was not removed: %v", err)
	}
}

func deviceIdentityForTest(t *testing.T, path string) string {
	t.Helper()
	identity, err := deviceID(path)
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

func TestCorruptStatusIsIgnoredAndRemovedDuringRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if readStatusFile(path) != nil {
		t.Fatal("corrupt status should not decode")
	}
	recoverOwnedProcesses(path, fakeKMonad(t))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("corrupt status was not removed: %v", err)
	}
}

func TestAcquireLockReportsRuntimeDirectoryFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime-file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", path)
	if _, _, err := acquireLock(); err == nil {
		t.Fatal("expected runtime directory creation failure")
	}
}

func TestWatcherLossIsRecoveredByRecreatingWatcher(t *testing.T) {
	previous := newWatcher
	var calls atomic.Int32
	newWatcher = func() (*fsnotify.Watcher, error) {
		if calls.Add(1) == 1 {
			watcher, err := fsnotify.NewWatcher()
			if err == nil {
				_ = watcher.Close()
			}
			return watcher, err
		}
		return nil, errors.New("watcher unavailable")
	}
	defer func() { newWatcher = previous }()
	m := testManager(t, t.TempDir(), fakeKMonad(t))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	m.run(ctx, time.Millisecond)
	if calls.Load() < 2 {
		t.Fatalf("watcher was not recreated after loss: %d attempts", calls.Load())
	}
}

func TestSystemdNotifySendsDatagram(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "notify.sock")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socketPath, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("NOTIFY_SOCKET", socketPath)
	host.NotifyReady()
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 128)
	n, _, err := listener.ReadFromUnix(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if string(buffer[:n]) != "READY=1\nSTATUS=KMonad device manager is running\n" {
		t.Fatalf("unexpected notification: %q", buffer[:n])
	}
}

func TestSystemdWatchdogSendsHeartbeat(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "notify.sock")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socketPath, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("NOTIFY_SOCKET", socketPath)
	t.Setenv("WATCHDOG_USEC", "20000")
	var progress atomic.Int64
	progress.Store(time.Now().UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serviceWatchdog(ctx, &progress)
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 128)
	n, _, err := listener.ReadFromUnix(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if string(buffer[:n]) != "WATCHDOG=1\n" {
		t.Fatalf("unexpected watchdog notification: %q", buffer[:n])
	}
}

func TestSystemdWatchdogSuppressesStaleProgress(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "notify.sock")
	listener, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socketPath, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("NOTIFY_SOCKET", socketPath)
	t.Setenv("WATCHDOG_USEC", "20000")
	var progress atomic.Int64
	progress.Store(time.Now().Add(-time.Second).UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serviceWatchdog(ctx, &progress)
	if err := listener.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 128)
	if _, _, err := listener.ReadFromUnix(buffer); err == nil {
		t.Fatal("stale progress unexpectedly produced a watchdog heartbeat")
	}
}

func TestLastKnownGoodProcessSurvivesInvalidConfigurationUpdate(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	root := t.TempDir()
	config := filepath.Join(root, "keyboard.kbd")
	writeKBD(t, config, "/dev/null")
	command := scriptCommand(t, `if [ "${1:-}" = --dry-run ] && grep -q invalid "$2"; then exit 1; fi; if [ "${1:-}" != --dry-run ]; then trap 'exit 0' TERM INT; while :; do sleep 0.01; done; fi`)
	m := testManager(t, root, command)
	m.reconcile(time.Now())
	state := m.states[config]
	if state == nil || state.process == nil {
		t.Fatal("initial known-good configuration did not start")
	}
	pid := state.process.pid
	if err := os.WriteFile(config, []byte("invalid (defcfg input (device-file \"/dev/null\"))\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.reconcile(time.Now())
	if state.process == nil || state.process.pid != pid {
		t.Fatal("invalid update displaced the last-known-good process")
	}
	if state.pendingSignature == "" {
		t.Fatal("invalid update was not recorded as pending")
	}
	entries, err := os.ReadDir(filepath.Dir(state.process.launchPath))
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(state.process.launchPath) {
		t.Fatalf("failed validation left snapshots behind: %v, %v", entries, err)
	}
	m.statusPath = filepath.Join(runtime, "status.json")
	m.writeStatus()
	localSettings := settings{configDir: root, kmonadCommand: fakeKMonad(t), maxConfigBytes: defaultMaxConfigBytes}
	output := captureStdout(t, func() { doctor(localSettings, true) })
	if !strings.Contains(output, "Live manager: keyboard.kbd: KMonad dry-run failed") {
		t.Fatalf("doctor omitted the service validation failure: %s", output)
	}
}

func TestWorkspaceAndSourceErrorsAreDistinguishable(t *testing.T) {
	root, runtime := t.TempDir(), t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	workspace := filepath.Join(runtime, "kmonad-device-manager-snapshots")
	if err := os.WriteFile(workspace, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := probeSnapshotWorkspace(); err == nil || !strings.Contains(err.Error(), workspace) {
		t.Fatalf("missing workspace diagnostic: %v", err)
	}
	writeKBD(t, filepath.Join(root, "a.kbd"), "/dev/null")
	if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(root, "b.kbd")); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, root, fakeKMonad(t))
	m.statusPath = filepath.Join(runtime, "status.json")
	m.reconcile(time.Now())
	status := readStatusFile(m.statusPath)
	if status == nil || len(status.Configurations) != 2 ||
		!strings.Contains(status.Configurations[0].FailureReason, "snapshot workspace") ||
		!strings.Contains(status.Configurations[1].FailureReason, "cannot read configuration") {
		t.Fatalf("unexpected local diagnostics: %+v", status)
	}
}

func TestAttachProcessCgroupIntegration(t *testing.T) {
	root := os.Getenv("KMONAD_TEST_CGROUP_ROOT")
	if root == "" {
		t.Skip("set KMONAD_TEST_CGROUP_ROOT to a delegated cgroup v2 directory")
	}
	command := fakeKMonad(t)
	cmd := exec.Command(command, "keyboard.kbd")
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KMONAD_CGROUP_ROOT", root)
	release, err := host.ResourcePolicy()("keyboard.kbd", cmd.Process.Pid)
	t.Cleanup(func() {
		signalProcessID(cmd.Process.Pid, platform.SignalKill)
		_ = cmd.Wait()
		if release != nil {
			if err := release(); err != nil {
				t.Error(err)
			}
		}
	})
	if err != nil {
		t.Fatalf("cannot attach process to delegated cgroup: %v", err)
	}
}

func TestReadDeviceFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keyboard.kbd")
	content := "(defcfg\n  input(device-file \"/dev/input/event0\")\n)\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	value, err := readDeviceFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if value != "/dev/input/event0" {
		t.Fatalf("expected device path, got %q", value)
	}
}

func TestDeviceFileParserIgnoresCommentsAndStringContents(t *testing.T) {
	content := []byte(`(defcfg
  ;; input (device-file "/dev/wrong")
  output (uinput-sink "input (device-file \\\"/dev/wrong\\\")")
  input(device-file "/dev/input/event0")
)`)
	device, err := deviceFileFromData(content)
	if err != nil {
		t.Fatal(err)
	}
	if device != "/dev/input/event0" {
		t.Fatalf("expected /dev/input/event0, got %q", device)
	}
}

func TestDeviceFileParserRejectsUnterminatedStrings(t *testing.T) {
	if _, err := deviceFileFromData([]byte(`(defcfg input (device-file "/dev/input/event0)`)); err == nil {
		t.Fatal("expected unterminated string to fail")
	}
}

func TestSecondsRejectsOverflow(t *testing.T) {
	if got := seconds("0"); got != 0 {
		t.Fatalf("expected zero duration for zero input, got %s", got)
	}
	if got := seconds("999999999999999999999999"); got != 0 {
		t.Fatalf("expected zero duration for overflow, got %s", got)
	}
	if got := seconds("3"); got != 3*time.Second {
		t.Fatalf("unexpected valid duration: %s", got)
	}
}

func TestReconcileStartsReadyPrimaryAndSkipsDuplicate(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(configDir, "one.kbd")
	duplicate := filepath.Join(configDir, "two.kbd")
	missing := filepath.Join(configDir, "missing.kbd")
	writeKBD(t, primary, "/dev/null")
	writeKBD(t, duplicate, "/dev/null")
	writeKBD(t, missing, filepath.Join(root, "not-connected"))

	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())

	if m.states[primary] == nil || m.states[primary].process == nil {
		t.Fatal("expected primary configuration to be running")
	}
	if _, ok := m.states[duplicate]; ok {
		t.Fatal("duplicate configuration should not be started")
	}
	if _, ok := m.states[missing]; ok {
		t.Fatal("disconnected configuration should not be tracked")
	}
	if m.duplicates[duplicate] == "" {
		t.Fatal("expected duplicate configuration to be recorded")
	}
}

func TestReconcileRefusesWorldWritableConfiguration(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "unsafe.kbd")
	writeKBD(t, config, "/dev/null")
	if err := os.Chmod(config, 0o666); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())
	if _, ok := m.states[config]; ok {
		t.Fatal("world-writable configuration should not be started")
	}
}

func TestReconcileRefusesWorldWritableConfigurationDirectory(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(configDir, 0o777); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "unsafe.kbd")
	writeKBD(t, config, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())
	if _, ok := m.states[config]; ok {
		t.Fatal("world-writable configuration directory should not be started")
	}
}

func TestReconcileHonorsConfigurationLimit(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(configDir, "one.kbd")
	second := filepath.Join(configDir, "two.kbd")
	writeKBD(t, first, "/dev/null")
	writeKBD(t, second, "/dev/zero")
	m := testManager(t, configDir, fakeKMonad(t))
	m.maxConfigs = 1
	m.reconcile(time.Now())
	if m.states[first] == nil || m.states[first].process == nil {
		t.Fatal("expected the first configuration to run")
	}
	if _, ok := m.states[second]; ok {
		t.Fatal("configuration beyond the limit should not run")
	}
}

func TestReconcileDuplicateFailsOverWhenPrimaryIsRemoved(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(configDir, "one.kbd")
	duplicate := filepath.Join(configDir, "two.kbd")
	writeKBD(t, primary, "/dev/null")
	writeKBD(t, duplicate, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}
	m.reconcile(time.Now())
	if m.states[duplicate] == nil || m.states[duplicate].process == nil {
		t.Fatal("expected duplicate configuration to take over")
	}
	if _, ok := m.states[primary]; ok {
		t.Fatal("removed primary configuration should not remain tracked")
	}
}

func TestReconcileRestartsWhenDeviceTargetChanges(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	device := filepath.Join(root, "device")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/null", device); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "one.kbd")
	writeKBD(t, config, device)
	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())
	oldPID := m.states[config].process.pid
	if err := os.Remove(device); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/zero", device); err != nil {
		t.Fatal(err)
	}
	m.reconcile(time.Now())
	newPID := m.states[config].process.pid
	if newPID == oldPID {
		t.Fatalf("expected a new process after device replacement, still have PID %d", oldPID)
	}
}

func TestReconcileBacksOffARepeatedCrash(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(configDir, "crash.kbd")
	writeKBD(t, config, "/dev/null")
	m := testManager(t, configDir, fakeKMonad(t))
	m.reconcile(time.Now())
	process := m.states[config].process
	waitFor(t, func() bool { return !processStillRunning(process) })
	now := time.Now()
	m.reconcile(now)
	state := m.states[config]
	if state.failures != 1 {
		t.Fatalf("expected one recorded failure, got %d", state.failures)
	}
	if !state.retryAfter.After(now) {
		t.Fatal("expected a future retry deadline")
	}
	if state.process != nil {
		t.Fatal("crashed process should not be immediately restarted")
	}
}

func TestLockPreventsConcurrentManagers(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	first, _, err := acquireLock()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(first)
	second, _, err := acquireLock()
	if !errors.Is(err, errLockHeld) {
		t.Fatalf("expected lock contention, got file=%v err=%v", second, err)
	}
}

func TestJSONLogIncludesStructuredFields(t *testing.T) {
	var output bytes.Buffer
	previousOutput := logOutput
	logOutput = &output
	defer func() { logOutput = previousOutput }()
	t.Setenv("KMONAD_LOG_FORMAT", "json")

	logConfigEvent("process_started", "/tmp/keyboard.kbd", "KMonad process started", map[string]any{"pid": 42})
	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record["event"] != "process_started" || record["config"] != "keyboard.kbd" || record["pid"] != float64(42) {
		t.Fatalf("unexpected structured log: %#v", record)
	}
}

func TestJSONModeWrapsKMonadOutput(t *testing.T) {
	var output bytes.Buffer
	previousOutput := logOutput
	logOutput = &output
	defer func() { logOutput = previousOutput }()
	t.Setenv("KMONAD_LOG_FORMAT", "json")

	stdout, stderr := childOutputWriters("/tmp/keyboard.kbd")
	if _, err := stdout.Write([]byte("standard output\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := stderr.Write([]byte("standard error\n")); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected two JSON log records, got %q", output.String())
	}
	for index, expectedEvent := range []string{"kmonad_stdout", "kmonad_stderr"} {
		var record map[string]any
		if err := json.Unmarshal([]byte(lines[index]), &record); err != nil {
			t.Fatalf("child output is not valid JSON: %q: %v", lines[index], err)
		}
		if record["event"] != expectedEvent || record["config"] != "keyboard.kbd" {
			t.Fatalf("unexpected child output record: %#v", record)
		}
	}
}

func TestRefreshWatchesConfigurationAndDeviceDirectories(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	deviceDir := filepath.Join(root, "devices")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deviceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	device := filepath.Join(deviceDir, "keyboard")
	if err := os.Symlink("/dev/null", device); err != nil {
		t.Fatal(err)
	}
	writeKBD(t, filepath.Join(configDir, "keyboard.kbd"), device)
	m := testManager(t, configDir, fakeKMonad(t))
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	m.refreshWatches(watcher)
	if _, configWatched := m.watchPaths[configDir]; !configWatched {
		t.Fatalf("expected config and device directories to be watched: %#v", m.watchPaths)
	}
	if _, deviceWatched := m.watchPaths[deviceDir]; !deviceWatched {
		t.Fatalf("expected config and device directories to be watched: %#v", m.watchPaths)
	}
}

func TestRefreshWatchesRetriesMissingDirectories(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	m := testManager(t, configDir, fakeKMonad(t))
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	m.refreshWatches(watcher)
	if _, watched := m.watchPaths[configDir]; watched {
		t.Fatalf("missing directory was recorded as watched: %#v", m.watchPaths)
	}
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m.refreshWatches(watcher)
	if _, watched := m.watchPaths[configDir]; !watched {
		t.Fatalf("directory was not watched after it appeared: %#v", m.watchPaths)
	}
}

func TestRefreshWatchesReaddsRecreatedDirectory(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := testManager(t, configDir, fakeKMonad(t))
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()

	m.refreshWatches(watcher)
	if _, watched := m.watchPaths[configDir]; !watched {
		t.Fatal("initial configuration directory was not watched")
	}
	if err := os.Remove(configDir); err != nil {
		t.Fatal(err)
	}
	m.refreshWatches(watcher)
	if _, watched := m.watchPaths[configDir]; watched {
		t.Fatal("removed configuration directory remained marked as watched")
	}
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m.refreshWatches(watcher)
	if _, watched := m.watchPaths[configDir]; !watched {
		t.Fatal("recreated configuration directory was not watched")
	}
}

func TestRecoverOwnedProcessFromStaleStatus(t *testing.T) {
	command := fakeKMonad(t)
	config := filepath.Join(t.TempDir(), "recover.kbd")
	cmd := exec.Command(command, config)
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		signalProcessID(cmd.Process.Pid, platform.SignalKill)
		_ = cmd.Wait()
	})
	start := processStartTime(cmd.Process.Pid)
	if start == 0 {
		t.Fatal("could not read owned process start time")
	}
	statusPath := filepath.Join(t.TempDir(), "status.json")
	data, err := json.Marshal(statusFile{ConfigDir: filepath.Dir(config), Configurations: []statusConfig{{
		Name:         filepath.Base(config),
		ProcessID:    cmd.Process.Pid,
		ProcessStart: start,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	recoverOwnedProcesses(statusPath, command)
	if pidExists(cmd.Process.Pid) {
		t.Fatal("stale owned process was not terminated")
	}
	if _, err := os.Stat(statusPath); !os.IsNotExist(err) {
		t.Fatalf("expected stale status file to be removed, got %v", err)
	}
	_ = cmd.Wait()
}

func TestRecoverOwnedProcessRejectsReusedPID(t *testing.T) {
	command := fakeKMonad(t)
	config := filepath.Join(t.TempDir(), "recover.kbd")
	cmd := exec.Command(command, config)
	host.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		signalProcessID(cmd.Process.Pid, platform.SignalKill)
		_ = cmd.Wait()
	}()
	statusPath := filepath.Join(t.TempDir(), "status.json")
	data, err := json.Marshal(statusFile{Configurations: []statusConfig{{
		Name:         filepath.Base(config),
		ProcessID:    cmd.Process.Pid,
		ProcessStart: processStartTime(cmd.Process.Pid) + 1,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	recoverOwnedProcesses(statusPath, command)
	if !pidExists(cmd.Process.Pid) {
		t.Fatal("PID start-time mismatch should not terminate the process")
	}
}

func FuzzReadDeviceFile(f *testing.F) {
	f.Add("(defcfg input (device-file \"/dev/null\"))")
	f.Add("; input (device-file \"/dev/null\")")
	f.Fuzz(func(t *testing.T, content string) {
		path := filepath.Join(t.TempDir(), "config.kbd")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, _ = readConfig(path)
	})
}

func TestPortableFeatureReporting(t *testing.T) {
	features := platform.Features{Description: "fixture", Discovery: true, IndependentKeyboards: true}
	got := map[CapabilityName]bool{}
	for _, c := range managerCapabilitiesFor(true, features) {
		got[c.Name] = c.Available
	}
	if !got[CapabilityDeviceDiscovery] || got[CapabilityDeviceInputScan] || got[CapabilityMultipleIndependentKeyboards] || got[CapabilityInputTargetDeviceFile] {
		t.Fatalf("incorrect partial support: %v", got)
	}
}
