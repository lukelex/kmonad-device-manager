//go:build linux || darwin || windows

package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

// Exercise the desktop owner loop on Linux too, using real process, lock,
// filesystem and transport adapters. Only the session binding is synthetic.
type sessionFixture struct{ platform.System }

func (sessionFixture) Supported() bool { return false }
func (sessionFixture) Features() platform.Features {
	return platform.Features{SharedSupervision: true, Discovery: true, Rendering: true, Adoption: true, Validation: true}
}
func (sessionFixture) KMonadForms() platform.KMonadForms {
	return platform.KMonadForms{SharedInput: "fixture", Output: "fixture-sink"}
}
func (sessionFixture) DeviceID(path string) (string, error) {
	if path != "fixture" {
		return "", errors.New("not a session")
	}
	return "shared-session", nil
}
func (sessionFixture) DeviceAvailability(path string) platform.DeviceAvailability {
	if path == "fixture" {
		return platform.DeviceConnected
	}
	return platform.DeviceUnsupported
}

type unavailableAPI struct{ platform.System }

func (unavailableAPI) APISocketPath() (string, error) { return "", errors.New("API disabled for test") }

func TestPortableDesktopService(t *testing.T) {
	t.Run("managed", func(t *testing.T) { exerciseDesktopService(t, true) })
	t.Run("external without API", func(t *testing.T) { exerciseDesktopService(t, false) })
	t.Run("serial", func(t *testing.T) {
		serialHost(t)
		exerciseDesktopService(t, true)
	})
}

func TestPortableIndependentSerialRecovery(t *testing.T) {
	s := serialHost(t)
	dir := t.TempDir()
	command := filepath.Join(dir, "keyboard.exe")
	if output, err := exec.Command("go", "build", "-o", command, "./testdata/desktop-child").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	t.Setenv("KDM_TEST_LAUNCH", filepath.Join(dir, "started"))
	m := testManager(t, dir, command)
	m.stopTimeout = 3 * time.Second
	m.dryRunTimeout = 5 * time.Second
	m.watchdogTimeout = time.Minute
	a, b := filepath.Join(dir, "a.kbd"), filepath.Join(dir, "b.kbd")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	left, _ := s.KMonadForms().BindingDefcfg(s.devices[0])
	right, _ := s.KMonadForms().BindingDefcfg(s.devices[1])
	write(a, left)
	write(b, left)
	reconcile := func() { m.reconcile(time.Now()) }
	reconcile()
	if len(m.states) != 0 || len(m.duplicates) != 2 {
		t.Fatal("cold conflict elected a winner")
	}
	m.maxConfigs = 1
	reconcile()
	if m.states[a] == nil || m.states[a].process == nil || m.states[b] != nil {
		t.Fatal("over-limit configuration blocked the admitted keyboard")
	}
	m.maxConfigs = 2
	write(b, right)
	reconcile()
	running := func(path string) string {
		t.Helper()
		state := m.states[path]
		if state == nil || state.process == nil || !processStillRunning(state.process) {
			t.Fatalf("missing child: %s %+v", path, state)
		}
		return state.process.launchPath
	}
	first, second := running(a), running(b)
	write(a, right)
	reconcile()
	crash := m.states[b].process
	signalProcess(crash, platform.SignalKill)
	select {
	case <-crash.done:
	case <-time.After(5 * time.Second):
		t.Fatal("second child did not exit")
	}
	reconcile()
	m.reconcile(time.Now().Add(time.Hour))
	if running(b) == second || running(a) != first {
		t.Fatal("rejected edit blocked sibling crash recovery")
	}
	s.devices[1].Availability = platform.DeviceDisconnected
	reconcile()
	if m.states[b] != nil || running(a) != first {
		t.Fatal("sibling disconnect displaced original owner")
	}
	s.devices[1].Availability = platform.DeviceConnected
	reconcile()
	second = running(b)
	for _, edit := range []string{right, "(defcfg input (iokit-name))", `(defcfg input (iokit-name "Twin"))`, left + "\nINVALID"} {
		write(a, edit)
		reconcile()
		if running(a) != first || running(b) != second {
			t.Fatal("bad edit displaced a live owner")
		}
	}
	write(a, left)
	reconcile()
	s.devices[0].Availability = platform.DeviceDisconnected
	reconcile()
	if m.states[a] != nil || running(b) != second {
		t.Fatal("unplug affected sibling")
	}
	s.devices[0].Availability = platform.DeviceConnected
	s.devices[0].NodePath = "ioreg:99"
	reconcile()
	if running(a) == first || running(b) != second {
		t.Fatal("failed independent reconnect")
	}
	crashed := m.states[a].process
	signalProcess(crashed, platform.SignalKill)
	select {
	case <-crashed.done:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit")
	}
	reconcile()
	m.reconcile(time.Now().Add(time.Hour))
	if running(a) == crashed.launchPath || running(b) != second {
		t.Fatal("failed independent crash recovery")
	}
}

func exerciseDesktopService(t *testing.T, api bool) {
	serial, exact := host.(*serialFixture)
	root := t.TempDir()
	if host.Platform() == "darwin" {
		short, err := os.MkdirTemp("/tmp", "kdm")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(short) })
		root = short
	}
	command := filepath.Join(root, "fixture child.exe")
	cli := filepath.Join(root, "manager client.exe")
	if exact {
		if output, err := exec.Command("go", "build", "-o", cli, "../../cmd/kmonad-device-manager").CombinedOutput(); err != nil {
			t.Fatalf("build CLI: %v: %s", err, output)
		}
	}
	if output, err := exec.Command("go", "build", "-o", command, "./testdata/desktop-child").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if host.Platform() == "linux" {
		previous := host
		if !exact {
			host = sessionFixture{previous}
		}
		t.Cleanup(func() { host = previous })
		if err := os.Chmod(root, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, "config")
	if !api {
		previous := host
		host = unavailableAPI{previous}
		t.Cleanup(func() { host = previous })
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "started")
	for _, key := range []string{"HOME", "APPDATA", "LOCALAPPDATA", "XDG_RUNTIME_DIR", "XDG_STATE_HOME"} {
		t.Setenv(key, root)
	}
	t.Setenv("STATE_DIRECTORY", "")
	t.Setenv("KMONAD_CONFIG_DIR", dir)
	t.Setenv("KMONAD_COMMAND", command)
	t.Setenv("KDM_TEST_LAUNCH", marker)
	t.Setenv("KMONAD_POLL_INTERVAL", "1")
	base, err := host.RuntimeDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "shared.kbd")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	source := fmt.Sprintf("(defcfg input (%s) output (%s))", host.KMonadForms().SharedInput, host.KMonadForms().Output)
	deviceID := "scope:all"
	if exact {
		source, err = serial.KMonadForms().BindingDefcfg(serial.devices[0])
		if err != nil {
			t.Fatal(err)
		}
		deviceID = opaqueDeviceID(serial.devices[0].Identity)
	}
	write(source)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- Run(ctx, nil, "test") }()
	defer func() {
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("exit %d", code)
			}
		case <-time.After(10 * time.Second):
			t.Error("service shutdown timed out")
		}
	}()
	wait := func(check func(statusConfig) bool) statusConfig {
		t.Helper()
		until := time.Now().Add(20 * time.Second)
		for time.Now().Before(until) {
			if status := readStatusFile(filepath.Join(base, "status.json")); status != nil && len(status.Configurations) == 1 && check(status.Configurations[0]) {
				return status.Configurations[0]
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("service did not reach expected state")
		return statusConfig{}
	}
	first := wait(func(c statusConfig) bool { b, _ := os.ReadFile(marker); return c.Healthy && string(b) == source })
	if first.LaunchPath == path || first.LaunchPath == "" {
		t.Fatal("expected private snapshot")
	}
	if !api {
		write("(defcfg input (foreign))")
		wait(func(c statusConfig) bool { return c.Healthy && c.ProcessID == first.ProcessID && c.FailureReason != "" })
		write(source)
		wait(func(c statusConfig) bool { return c.Healthy && c.ProcessID == first.ProcessID && c.FailureReason == "" })
		if err := os.WriteFile(marker+".crash", nil, 0600); err != nil {
			t.Fatal(err)
		}
		restarted := wait(func(c statusConfig) bool { return c.Healthy && c.LaunchPath != first.LaunchPath })
		if _, err := os.Stat(first.LaunchPath); !os.IsNotExist(err) {
			t.Fatalf("crashed child snapshot: %v", err)
		}
		t.Cleanup(func() {
			if _, err := os.Stat(restarted.LaunchPath); !os.IsNotExist(err) {
				t.Fatalf("shutdown snapshot: %v", err)
			}
		})
		return
	}
	if _, apiErr, err := requestManagerAPI("manager.get", struct{}{}); err != nil || apiErr != nil {
		t.Fatalf("manager.get: %v %v", apiErr, err)
	}
	write(source + "\nINVALID")
	wait(func(c statusConfig) bool { return c.Healthy && c.ProcessID == first.ProcessID && c.FailureReason != "" })
	write(source + "\n;; replacement")
	wait(func(c statusConfig) bool { return c.Healthy && c.LaunchPath != first.LaunchPath })
	if _, err := os.Stat(first.LaunchPath); !os.IsNotExist(err) {
		t.Fatalf("old snapshot: %v", err)
	}
	operation := func(method string, params any) Operation {
		t.Helper()
		data, apiErr, err := requestManagerAPI(method, params)
		if err != nil || apiErr != nil {
			t.Fatalf("%s: %v %v", method, err, apiErr)
		}
		var result struct {
			Operation Operation `json:"operation"`
		}
		if err := json.Unmarshal(data, &result); err != nil || result.Operation.State != OperationSucceeded {
			t.Fatalf("%s: %s %v", method, data, err)
		}
		return result.Operation
	}
	adopted := operation("configuration.adopt", configurationAdoptParams{ConfigurationID: opaqueExternalConfigurationID(path), ExpectedRevision: externalContentRevision([]byte(source + "\n;; replacement"))})
	var conflict struct {
		Operation Operation `json:"operation"`
	}
	if data, rejection, err := requestManagerAPI("configuration.create", configurationApplyParams{Name: "Second", Model: ManagedConfigurationModel{DeviceID: "scope:all", Behavior: "(defsrc c)"}}); err != nil || rejection != nil || json.Unmarshal(data, &conflict) != nil || conflict.Operation.ReasonCode != ReasonDeviceConflicting {
		t.Fatalf("second shared mapping: %s %v %v", data, rejection, err)
	}
	var sibling Operation
	if exact {
		sibling = operation("configuration.create", configurationApplyParams{Name: "Sibling", Model: ManagedConfigurationModel{DeviceID: opaqueDeviceID(serial.devices[1].Identity), Behavior: "(defsrc a)\n(deflayer base c)"}})
	}
	next := operation("configuration.update", configurationApplyParams{ConfigurationID: adopted.Resource.ID, ExpectedRevision: &adopted.ConfigurationRevision, Model: ManagedConfigurationModel{DeviceID: deviceID, Behavior: "(defsrc a)"}})
	if next.ConfigurationRevision <= adopted.ConfigurationRevision {
		t.Fatal("managed update did not advance revision")
	}
	off := operation("configuration.set_enabled", configurationSetEnabledParams{ConfigurationID: next.Resource.ID, ExpectedRevision: next.ConfigurationRevision})
	on := operation("configuration.set_enabled", configurationSetEnabledParams{ConfigurationID: next.Resource.ID, ExpectedRevision: off.ConfigurationRevision, Enabled: true})
	if exact {
		for i, op := range []Operation{on, sibling} {
			data, rejection, err := requestManagerAPI("configuration.export", configurationExportParams{ConfigurationID: op.Resource.ID, Format: managerRenderedKBDFormat})
			var exported configurationExportResult
			if rejection != nil || err != nil || json.Unmarshal(data, &exported) != nil || !strings.Contains(exported.Content, serial.devices[i].CaptureInput) || exported.Digest != "sha256:"+configurationDigest([]byte(exported.Content)) {
				t.Fatalf("export %d: %s %v %v", i, data, rejection, err)
			}
			args := []string{"config", "export", op.Resource.ID, managerRenderedKBDFormat}
			text, err := exec.Command(cli, args...).CombinedOutput()
			if err != nil || string(text) != exported.Content {
				t.Fatalf("text export %d: %s %v", i, text, err)
			}
			raw, err := exec.Command(cli, append(args, "--json")...).CombinedOutput()
			var result configurationExportResult
			if err != nil || json.Unmarshal(raw, &result) != nil || result != exported {
				t.Fatalf("JSON export %d: %s %v", i, raw, err)
			}
		}
		bad, err := exec.Command(cli, "config", "export", on.Resource.ID, "portable", "--json").CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 || !json.Valid(bad) || !strings.Contains(string(bad), "invalid_arguments") {
			t.Fatalf("invalid export: %s %v", bad, err)
		}
		operation("configuration.delete", configurationDeleteParams{ConfigurationID: sibling.Resource.ID, ExpectedRevision: sibling.ConfigurationRevision})
	}
	operation("configuration.delete", configurationDeleteParams{ConfigurationID: next.Resource.ID, ExpectedRevision: on.ConfigurationRevision})
	wait(func(c statusConfig) bool { return c.Name == "shared.kbd" && c.Healthy })
	if data, err := os.ReadFile(path); err != nil || string(data) != source+"\n;; replacement" {
		t.Fatal("adoption changed external configuration")
	}
}

func TestPortableSharedInput(t *testing.T) {
	forms := platform.KMonadForms{SharedInput: "source", SharedName: true}
	for _, bad := range []string{`(defcfg input (other))`, `(defcfg input (source ""))`, `(defcfg input (source) input (source))`, `; (defcfg input (source))`} {
		if _, err := sharedInputFromData([]byte(bad), forms); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if got, err := sharedInputFromData([]byte(`(defcfg input (source "a:b"))`), forms); err != nil || got != "source:a:b" {
		t.Fatalf("got %s %v", got, err)
	}
	forms.Output = "sink"
	for _, id := range []string{"scope:all", `scope:product:USB "keyboard":42`} {
		header, err := forms.SharedDefcfg(id)
		if err != nil {
			t.Fatal(err)
		}
		target, err := sharedInputFromData([]byte(header), forms)
		if err != nil || forms.ScopeID(target) != id {
			t.Fatalf("lost scope %s: %q %v", id, target, err)
		}
	}
	for _, bad := range []string{"dev_keyboard", "scope:product:", "scope:product:\n", ""} {
		if _, err := forms.SharedDefcfg(bad); err == nil {
			t.Fatalf("broadened %q to shared capture", bad)
		}
	}
}

func TestPortableSharedObservationPausesSession(t *testing.T) {
	previous := host
	host = sessionFixture{previous}
	t.Cleanup(func() { host = previous })
	m := &manager{identification: &identificationSession{platformID: "one physical device"}}
	if !m.identifyingDevice("shared-session") {
		t.Fatal("shared mapping would restart during identification")
	}
	m.identification = nil
	m.probe = &probeSession{platformID: "one physical device"}
	if !m.probingDevice("shared-session") {
		t.Fatal("shared mapping would restart during a probe")
	}
	m.probe = nil
	if m.probingDevice("shared-session") || m.identifyingDevice("shared-session") {
		t.Fatal("mapping remains paused after cancellation")
	}
}

func TestPortableControlledEngine(t *testing.T) {
	dir := t.TempDir()
	cmd := filepath.Join(dir, "fixture child.exe")
	if out, err := exec.Command("go", "build", "-o", cmd, "./testdata/desktop-child").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	m := manager{kmonadCommand: cmd, managedConfigDir: filepath.Join(dir, "configurations")}
	m.probeKMonadVersion(t.Context())
	if m.kmonad.Features == nil || !m.kmonad.Features.StatusJSON {
		t.Fatal(m.kmonad)
	}
	path := filepath.Join(dir, "layout.kbd")
	t.Setenv("KDM_ENGINE_SETTINGS", `{"`+m.engineID(path)+`":{"persist":true}}`)
	child, c, err := m.startWithPreferences(cmd, path, path, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	p := newProcessState(child)
	p.launchPath = path
	stop := make(chan struct{})
	done := make(chan struct{})
	defer func() {
		close(stop)
		signalProcess(p, platform.SignalKill)
		_ = child.Wait()
		closeProcessHandle(p)
		<-done
	}()
	go func() { defer close(done); c.run(p, stop) }()
	r := (runtimeTarget{c, "status"}).execute(t.Context())
	if r.err != nil || r.result.(runtimeStatus).KeyLock != "armed" || !m.processHealthy(path, p) {
		t.Fatalf("controlled child failed: %#v", r)
	}
}
