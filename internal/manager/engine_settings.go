package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/lukelex/kmonad-device-manager/internal/platform"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// Only expose data to clients. The reporter executable, its arguments and
// filesystem paths always come from the service environment.
type engineSettings struct {
	Control      bool                 `json:"control"`
	Persist      bool                 `json:"persist"`
	Statistics   bool                 `json:"statistics"`
	Apps         map[string]string    `json:"apps"`
	Titles       []platform.TitleRule `json:"titles,omitempty"`
	MouseTimeout int                  `json:"mouse_timeout_ms,omitempty"`
	MouseLayer   string               `json:"mouse_layer"`
}

type settingsParams struct {
	Action          string          `json:"action"`
	ConfigurationID string          `json:"configuration_id"`
	Settings        *engineSettings `json:"settings,omitempty"`
}

type settingsResult struct {
	Settings           engineSettings `json:"settings"`
	Override           bool           `json:"override"`
	ReporterConfigured bool           `json:"reporter_configured"`
}

const maxSettingsBytes = 16384

func strictSettings(data []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func (s engineSettings) valid() bool {
	valid := func(v string) bool {
		return v != "" && len(v) <= 256 && strings.TrimSpace(v) == v && !strings.ContainsAny(v, "\r\n\x00")
	}
	for k, v := range s.Apps {
		if !valid(k) || !valid(v) {
			return false
		}
	}
	if s.MouseTimeout < 0 || s.MouseTimeout > 60000 || s.MouseTimeout != 0 && s.MouseLayer == "" {
		return false
	}
	for _, rule := range s.Titles {
		if !valid(rule.App) || !valid(rule.Alias) || !valid(rule.Pattern) || s.Apps[rule.Alias] == "" {
			return false
		}
		if _, err := path.Match(rule.Pattern, ""); err != nil {
			return false
		}
	}
	b, _ := json.Marshal(s)
	return len(b) <= maxSettingsBytes && (s.MouseLayer == "" || valid(s.MouseLayer))
}

func (p settingsParams) valid() bool {
	if p.ConfigurationID == "" {
		return false
	}
	switch p.Action {
	case "get", "reset":
		return p.Settings == nil
	case "set":
		return p.Settings != nil && p.Settings.valid()
	}
	return false
}

func settingsCLI(args []string, jsonOutput bool) int {
	bad := func() int {
		return usageFailure(jsonOutput, "expected settings get ID, reset ID or set ID JSON with valid engine preferences")
	}
	if len(args) < 2 || len(args) > 3 {
		return bad()
	}
	p := settingsParams{Action: args[0], ConfigurationID: args[1]}
	if len(args) == 3 && (p.Action != "set" || !strictSettings([]byte(args[2]), &p.Settings)) {
		return bad()
	}
	if !p.valid() {
		return bad()
	}
	data, failure, err := requestManagerAPI("runtime.settings", p)
	if clientFailed(jsonOutput, failure, err) {
		return 1
	}
	if jsonOutput {
		return printJSON(data)
	}
	var r settingsResult
	if err := json.Unmarshal(data, &r); err != nil {
		return invalidResponse(jsonOutput, err)
	}
	s := r.Settings
	fmt.Printf("Override: %t\nReporter configured: %t\nControl requested: %t\nPersistence: %t\nStatistics: %t\nApplications: %v\nMouse layer: %s\n", r.Override, r.ReporterConfigured, s.Control, s.Persist, s.Statistics, s.Apps, s.MouseLayer)
	if s.MouseTimeout != 0 {
		fmt.Printf("Mouse idle: %d ms\n", s.MouseTimeout)
	}
	for _, rule := range s.Titles {
		fmt.Printf("Title: %s %q → %s\n", rule.App, rule.Pattern, rule.Alias)
	}
	return 0
}

func (m *manager) settingsPath(id string) string {
	return filepath.Join(m.engineStateDir(), id+".json")
}

func (m *manager) readSettings(id string) (*engineSettings, error) {
	if m.engineStateDir() == "" {
		return nil, nil
	}
	b, err := readFileLimited(m.settingsPath(id), maxSettingsBytes)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s *engineSettings
	if !strictSettings(b, &s) || s == nil || !s.valid() {
		return nil, fmt.Errorf("invalid saved preferences")
	}
	return s, nil
}

func (m *manager) configureEngine(raw json.RawMessage) commandResult {
	failure := func(code, msg string) commandResult {
		return commandResult{err: &apiError{Code: code, Message: msg}, followUp: noFollowUp}
	}
	var p settingsParams
	if !strictSettings(raw, &p) || !p.valid() {
		return failure("invalid_request", "invalid engine settings")
	}
	id := p.ConfigurationID
	if m.pendingSettings[id] != nil {
		return failure("busy", "preferences are being activated")
	}
	path := m.runtimePath(id)
	if path == "" || !validConfigurationID(id) {
		return failure("not_found", "unknown configuration")
	}
	if s := p.Settings; s != nil {
		if !m.supportsControl() || s.Persist && !m.kmonad.Features.StateFile {
			return failure("unsupported_capability", "engine does not advertise requested control or persistence option")
		}
		if host.Features().SharedSupervision && (len(s.Apps) > 0 || s.MouseLayer != "") {
			return failure("unsupported_capability", "automatic layers require Linux")
		}
	}
	env := environmentPreferences(path, id)
	result := settingsResult{Settings: env.engineSettings, ReporterConfigured: len(env.Reporter) > 0}
	if s := p.Settings; result.ReporterConfigured && s != nil && (s.MouseTimeout != 0 || len(s.Titles) > 0) {
		return failure("invalid_request", "configure title rules and idle timeout on your external reporter")
	}
	focus, mouse := result.ReporterConfigured, result.ReporterConfigured
	if !focus {
		focus, mouse = host.ReporterSources()
		result.ReporterConfigured = focus || mouse
	}
	unavailable := failure("unavailable", "cannot access engine settings storage")
	saved, err := m.readSettings(id)
	if p.Action == "get" {
		if err != nil {
			return unavailable
		}
		if saved != nil {
			result.Settings = *saved
			result.Override = true
		}
		return commandResult{result: result, followUp: noFollowUp}
	}
	if p.Settings != nil && (len(p.Settings.Apps) > 0 && !focus || p.Settings.MouseLayer != "" && !mouse) {
		return failure("invalid_request", "configure SWAYSOCK/I3SOCK for focus or KDM_MOUSE_DEVICE for motion in the service")
	}
	dir := m.engineStateDir()
	if dir == "" || host.PrepareStateDirectory(dir) != nil {
		return unavailable
	}
	if err == nil && reflect.DeepEqual(saved, p.Settings) {
		result.Override = saved != nil
		if saved != nil {
			result.Settings = *saved
		}
		return commandResult{result: result, followUp: noFollowUp}
	}
	if s := m.states[path]; s != nil && s.process != nil && err != nil && p.Action != "reset" {
		return unavailable
	}
	if err := m.saveSettings(id, p.Settings); err != nil {
		return unavailable
	}
	if p.Settings != nil {
		result.Settings = *p.Settings
		result.Override = true
	}
	if s := m.states[path]; s != nil && s.process != nil {
		if m.pendingSettings == nil {
			m.pendingSettings = map[string]*settingsActivation{}
		}
		pending := &settingsActivation{path: path, saved: saved, result: result, previous: s.process, reply: make(chan commandResult, 1)}
		m.pendingSettings[id] = pending
		s.preferencesChanged = true
		return commandResult{result: pending.reply, followUp: reconcileAfterCommand}
	}
	return commandResult{result: result, followUp: noFollowUp}
}

func (m *manager) saveSettings(id string, s *engineSettings) error {
	if s == nil {
		return host.RemoveState(m.settingsPath(id), false)
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return writeAtomicPrivateFile(m.settingsPath(id), data, 0600)
}

// All state changes run on the owner. Only the engine handshake runs outside
// it. A disconnected client does not abandon a partially applied change.
type settingsActivation struct {
	path               string
	saved              *engineSettings
	result             settingsResult
	previous, checking *processState
	reply              chan commandResult
	probe              chan bool
	deadline           time.Time
	restoring          bool
}

func (a *settingsActivation) observe(m *manager, now time.Time) (ready, finished bool) {
	s := m.states[a.path]
	if s == nil || s.process == nil || !processStillRunning(s.process) {
		return false, true
	}
	p := s.process
	if p == a.previous {
		return false, true
	}
	c := p.control
	if a.checking == nil {
		a.checking = p
		a.deadline = now.Add(max(3*time.Second, p.info.ActivationTimeout))
		if c != nil {
			probe := make(chan bool, 1)
			a.probe = probe
			go func() {
				r := (runtimeTarget{c, "status"}).execute(context.Background())
				probe <- r.err == nil && r.result.(runtimeStatus).Base != ""
			}()
		}
	}
	if p != a.checking || now.After(a.deadline) || p.controlUnavailable {
		return false, true
	}
	if c != nil && (c.failed.Load() || c.statsFailed.Load() || c.reporterStopped.Load() || c.persistence != nil && c.persistence.failed.Load()) {
		return false, true
	}
	if c != nil && !c.sourcesReady() {
		return false, false
	}
	if a.probe != nil {
		select {
		case ok := <-a.probe:
			if !ok {
				return false, true
			}
			a.probe = nil
		default:
			return false, false
		}
	}
	if now.Sub(p.startedAt) < 100*time.Millisecond || !m.processHealthy(a.path, p) {
		return false, false
	}
	return true, true
}

func (m *manager) checkSettings(now time.Time) bool {
	reconcile := false
	for id, a := range m.pendingSettings {
		finish := func(code, message string) {
			delete(m.pendingSettings, id)
			a.reply <- commandResult{err: &apiError{Code: code, Message: message}}
		}
		if m.runtimePath(id) != a.path {
			if err := m.saveSettings(id, a.saved); err != nil {
				finish("recovery_failed", "keyboard changed and preferences could not be restored")
				continue
			}
			finish("configuration_changed", "configuration changed during settings activation")
			continue
		}
		ok, done := a.observe(m, now)
		if !done {
			continue
		}
		if a.restoring {
			if ok {
				finish("activation_failed", "previous settings and keyboard operation restored")
			} else {
				finish("recovery_failed", "previous settings restored but keyboard recovery was not confirmed")
			}
			continue
		}
		if ok {
			delete(m.pendingSettings, id)
			a.reply <- commandResult{result: a.result}
			continue
		}
		if err := m.saveSettings(id, a.saved); err != nil {
			finish("recovery_failed", "could not restore prior settings")
			continue
		}
		s := m.states[a.path]
		if s == nil {
			finish("recovery_failed", "preferences restored; keyboard is no longer connected")
			continue
		}
		s.preferencesChanged = s.process != a.previous
		s.retryAfter = time.Time{}
		if !s.preferencesChanged {
			finish("activation_failed", "layout validation failed; original keyboard retained")
			continue
		}
		a.restoring = true
		a.previous = s.process
		a.checking = nil
		a.probe = nil
		reconcile = true
	}
	return reconcile
}
