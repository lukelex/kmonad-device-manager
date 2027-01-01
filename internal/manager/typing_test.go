package manager

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTypingWindowAndHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "typing.json")
	m := newMeter(path)
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	first := m.sample(now, "base", map[string]int{"KeyA": 49, "KeySpace": 1, "KeyLeftShift": 3})
	second := m.sample(now.Add(time.Second), "nav", map[string]int{"KeyDot": 10})
	idle := m.sample(now.Add(time.Minute), "nav", nil)
	if first.WPM != 10 || second.WPM != 12 || idle.WPM != 2 || first.LayerSeconds["nav"] != 0 || idle.LayerSeconds["nav"] != 1 {
		t.Fatal(first, second, idle)
	}
	m.save()
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "KeyA") {
		t.Fatal(err, string(data))
	}
	restored := newMeter(path)
	if restored.WPM != 0 || restored.Best != 12 || restored.Daily["2026-12-01"] != 63 || !strings.Contains(restored.dashboard(), "best 12") {
		t.Fatal(restored)
	}
}

func controlledTestEngine() KMonadInfo {
	return KMonadInfo{Features: &EngineCapabilities{Control: true, StateFile: true}}
}

func TestControlledEngine(t *testing.T) {
	if host.Platform() != "linux" {
		t.Skip("Linux control pipes")
	}
	path := filepath.Join(t.TempDir(), "fake")
	script := `#!/bin/sh
test "$1" = --control && test "$2" = snapshot || exit 1
read line
test "$line" = "stats on" || exit 2
echo '{"ok":true}'
read line
test "$line" = stats || exit 3
echo '{"ok":true,"presses":{"KeyA":25},"status":{"base":"base","layers":["nav"]}}'
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KDM_ENGINE_SETTINGS", `{"/example.kbd":{"statistics":true}}`)
	child, c, err := (&manager{kmonad: controlledTestEngine()}).startWithPreferences(path, "/example.kbd", "snapshot", io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	p := &processState{done: make(chan struct{})}
	done := make(chan struct{})
	go func() { c.run(p, p.done); close(done) }()
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("controller did not stop")
	}
	if got := p.typing.Load(); got == nil || got.WPM != 5 || got.LayerSeconds["nav"] != 1 {
		t.Fatal(got)
	}
}

func TestContextCommands(t *testing.T) {
	if host.Platform() != "linux" {
		t.Skip("Linux context reporter")
	}
	c := controller{backend: host, preferences: preferences{Reporter: []string{"/bin/echo", "focus code"}, engineSettings: engineSettings{Apps: map[string]string{"code": "editor"}}}}
	commands := make(chan string, 3)
	c.report(t.Context(), commands)
	close(commands)
	var got []string
	for line := range commands {
		got = append(got, line)
	}
	if strings.Join(got, ",") != "context editor,mouse,context" {
		t.Fatal(got)
	}
}

func TestPersistentEngineArguments(t *testing.T) {
	if host.Platform() != "linux" {
		t.Skip("Linux control pipes")
	}
	dir := t.TempDir()
	m := manager{kmonad: controlledTestEngine(), managedConfigDir: filepath.Join(dir, "configurations"), managedConfigs: map[string]managedConfiguration{}}
	path := filepath.Join(dir, "fake")
	if err := os.WriteFile(path, []byte(`#!/bin/sh
test "$1" = --control && test "$2" = --state-file && test "$3" = "$EXPECTED_STATE" && test "$4" = snapshot
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXPECTED_STATE", filepath.Join(dir, "engine", "cfg_0123.state"))
	t.Setenv("KDM_ENGINE_SETTINGS", `{"cfg_0123":{"persist":true}}`)
	for _, rev := range []uint64{1, 2} {
		cfg := managedConfiguration{ID: "cfg_0123", ContentRevision: rev}
		m.managedConfigs[cfg.ID] = cfg
		child, c, err := m.startWithPreferences(path, m.managedConfigurationPath(cfg), "snapshot", io.Discard, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if err := child.Wait(); err != nil {
			t.Fatal(err)
		}
		c.close()
	}
}

func TestReloadValidatedSnapshot(t *testing.T) {
	dir := t.TempDir()
	snapshot := func(s string) string {
		path, err := createSnapshot(dir, configSnapshotPrefix, []byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	p := processState{launchPath: snapshot("original"), control: &controller{calls: make(chan engineCall)}}
	for _, ok := range []bool{true, false} {
		data := "compatible"
		if !ok {
			data = "requires restart"
		}
		candidate := validatedConfig{launchPath: snapshot(data)}
		go func() {
			call := <-p.control.calls
			got, err := os.ReadFile(p.launchPath)
			if err != nil || string(got) != data || call.line != "reload" {
				t.Error("reload did not read candidate", err)
			}
			call.response <- engineReply{OK: ok}
		}()
		if p.reloadValidated(&candidate, time.Second) != ok {
			t.Fatal("unexpected reload outcome")
		}
		if got, err := os.ReadFile(candidate.launchPath); err != nil || string(got) != data {
			t.Fatal("lost restart snapshot", err)
		}
	}
	if p.reloadValidated(&validatedConfig{launchPath: snapshot("timeout")}, time.Millisecond) {
		t.Fatal("stalled engine acknowledged reload")
	}
}
