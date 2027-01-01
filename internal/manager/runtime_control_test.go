package manager

import (
	"io"
	"os"
	"testing"
	"time"
)

func TestRuntimeControl(t *testing.T) {
	for _, p := range []runtimeParams{{"id", "base", "nav\nreload"}, {"id", "status", "x"}, {"id", "term", "60001"}, {"id", "reload", ""}} {
		if p.line() != "" {
			t.Fatal(p)
		}
	}
	if runtimeCLI([]string{"term", "id", "-60001"}, true) != 2 {
		t.Fatal("expected usage error")
	}
	c := &controller{calls: make(chan engineCall)}
	m := manager{externalConfigs: map[string]externalConfiguration{"id": {Path: "layout"}}, states: map[string]*configState{"layout": {process: &processState{control: c}}}}
	target := m.runtimeTarget([]byte(`{"configuration_id":"id","action":"term","value":"-15"}`))
	go func() {
		call := <-c.calls
		call.response <- engineReply{OK: call.line == "term -15", Status: runtimeStatus{TermOffset: -15}}
	}()
	r := target.result.(runtimeTarget).execute(t.Context())
	if r.err != nil || r.result.(runtimeStatus).TermOffset != -15 {
		t.Fatal(r)
	}
}

func TestEngineSettings(t *testing.T) {
	const path = "/layout.kbd"
	id := opaqueExternalConfigurationID(path)
	s := &configState{}
	m := manager{kmonad: controlledTestEngine(), managedConfigDir: t.TempDir() + "/configurations", states: map[string]*configState{path: s}, externalConfigs: map[string]externalConfiguration{id: {Path: path}}}
	t.Setenv("KDM_ENGINE_SETTINGS", `{"/layout.kbd":{"reporter":["trusted"],"statistics":true}}`)
	request := func(fields string) commandResult {
		return m.configureEngine([]byte(`{"configuration_id":"` + id + `",` + fields + `}`))
	}
	for _, bad := range []string{`{"reporter":["untrusted"]}`, `{"history_dir":"/tmp"}`, `{"mouse_layer":"nav\nreload"}`, `{"apps":{"bad":""}}`, `{"mouse_timeout_ms":60001}`, `{"titles":[{"app":"browser","pattern":"[","alias":"bad"}]}`} {
		if r := request(`"action":"set","settings":` + bad); r.err == nil || s.preferencesChanged {
			t.Fatal(r)
		}
	}
	set := `"action":"set","settings":{"apps":{"app":"layer"},"mouse_layer":"mouse","persist":true}`
	if r := request(set); r.err != nil {
		t.Fatal(r.err)
	}
	s.preferencesChanged = false
	if r := request(set); r.err != nil || s.preferencesChanged {
		t.Fatal("repeated save scheduled restart", r.err)
	}
	got := request(`"action":"get"`).result.(settingsResult)
	if !got.Override || !got.ReporterConfigured || !got.Settings.Persist || got.Settings.Statistics || got.Settings.Apps["app"] != "layer" {
		t.Fatal(got)
	}
	reset := request(`"action":"reset"`).result.(settingsResult)
	if reset.Override || !reset.Settings.Statistics {
		t.Fatal(reset)
	}
	if settingsCLI([]string{"set", id, `{"reporter":[]}`}, true) != 2 {
		t.Fatal("accepted executable")
	}
}

func TestRuntimeSocket(t *testing.T) {
	path, server := startTestAPIServer(t)
	const layout = "/example.kbd"
	id := opaqueExternalConfigurationID(layout)
	c := &controller{calls: make(chan engineCall)}
	server.owner.externalConfigs = map[string]externalConfiguration{id: {Path: layout}}
	server.owner.states = map[string]*configState{layout: {process: &processState{control: c}}}
	reader, conn := dialAPI(t, path)
	writeAPIRequest(t, conn, `{"type":"request","id":"hello","method":"session.hello","params":{"supported_versions":[1]}}`)
	_ = readAPIResponse(t, reader)
	writeAPIRequest(t, conn, `{"type":"request","id":"runtime","method":"runtime.control","params":{"action":"toggle-lock","configuration_id":"`+id+`","value":"nav"}}`)
	select {
	case call := <-c.calls:
		if call.line != "toggle-lock nav" {
			t.Fatal(call.line)
		}
		// The owner must still answer a settings request while KMonad is busy.
		writeAPIRequest(t, conn, `{"type":"request","id":"settings","method":"runtime.settings","params":{"action":"get","configuration_id":"`+id+`"}}`)
		if r := readAPIResponse(t, reader); r.ID != "settings" || r.Error != nil {
			t.Fatal(r)
		}
		call.response <- engineReply{OK: true, Status: runtimeStatus{KeyLock: "armed", Recording: true}}
	case <-time.After(time.Second):
		t.Fatal("runtime request did not reach engine")
	}
	r := readAPIResponse(t, reader)
	if r.Error != nil || r.ID != "runtime" || r.Result.(map[string]any)["keyLock"] != "armed" {
		t.Fatal(r)
	}
}

func TestControlCapabilitiesAndEOF(t *testing.T) {
	f := engineCapabilities("[--control] [--status-json] [--state-file PATH]")
	if !f.Control || !f.StateFile || !f.StatusJSON || engineCapabilities("--controlled").Control {
		t.Fatal(f)
	}
	input, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c := &controller{input: output, output: input}
	output.Close()
	done := make(chan struct{})
	go func() { c.run(&processState{}, nil); close(done) }()
	select {
	case <-done:
		if !c.failed.Load() {
			t.Fatal("closed pipe was healthy")
		}
	case <-time.After(time.Second):
		t.Fatal("idle EOF was ignored")
	}
}

func TestRuntimeEventsCoalesceAndClear(t *testing.T) {
	c := &controller{}
	m := manager{states: map[string]*configState{"layout": {process: &processState{control: c}}}}
	c.updateStatus(runtimeStatus{Base: "typing"})
	m.publishRuntime()
	c.updateStatus(runtimeStatus{Base: "temporary"})
	c.updateStatus(runtimeStatus{Base: "typing"})
	m.publishRuntime()
	if len(m.events) != 1 || m.live[opaqueExternalConfigurationID("layout")].Base != "typing" {
		t.Fatal(m.events)
	}
	delete(m.states, "layout")
	m.publishRuntime()
	if len(m.events) != 2 || m.events[1].Data["runtime"] != nil {
		t.Fatal(m.events)
	}
}

func TestDoctorEngineFailures(t *testing.T) {
	c := &controller{persistence: &persistenceLog{dest: io.Discard}}
	c.Statistics = true
	c.Apps = map[string]string{"a": "b"}
	c.reporterStopped.Store(true)
	c.persistence.Write([]byte("Cannot save key"))
	c.persistence.Write([]byte("board settings: private"))
	s := configState{process: &processState{control: c}, lastReload: "reloaded"}
	d := newDoctorOutput(true)
	d.checkEngine(statusConfig{Name: "demo", Engine: s.engineHealth()})
	if d.failures != 2 || len(d.checks) != 4 {
		t.Fatal(d.checks)
	}
}

func TestDeclaredLayers(t *testing.T) {
	got := declaredLayers([]byte(`;; (deflayer comment)
#| (deflayer hidden) |#
(defcfg output (uinput-sink "(deflayer string)"))
(deflayer base a (macro (deflayer nested)))
(deflayer nav b)`))
	if len(got) != 2 || got[0] != "base" || got[1] != "nav" {
		t.Fatal(got)
	}
	if runtimeCLI([]string{"lock", "cfg"}, true) != 2 {
		t.Fatal("missing layer accepted")
	}
}

func TestStoppedStateReset(t *testing.T) {
	const path = "/demo.kbd"
	id := opaqueExternalConfigurationID(path)
	dir := t.TempDir()
	m := manager{managedConfigDir: dir + "/configs", externalConfigs: map[string]externalConfiguration{id: {Path: path}}}
	if err := os.Mkdir(m.engineStateDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.saveSettings(id, &engineSettings{Persist: true}); err != nil {
		t.Fatal(err)
	}
	file := m.engineStateDir() + "/" + id + ".state"
	if err := os.WriteFile(file, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	r := m.configureEngine([]byte(`{"configuration_id":"` + id + `","action":"reset-state"}`))
	if r.err != nil || !r.result.(settingsResult).Settings.Persist {
		t.Fatal(r)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if settingsCLI([]string{"import", id, file}, true) != 1 {
		t.Fatal("missing input file accepted")
	}
}
