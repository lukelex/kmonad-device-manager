package manager

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// Only expose data to clients. The reporter executable, its arguments and
// filesystem paths always come from the service environment.
type engineSettings struct {
	Control    bool              `json:"control"`
	Persist    bool              `json:"persist"`
	Statistics bool              `json:"statistics"`
	Apps       map[string]string `json:"apps"`
	MouseLayer string            `json:"mouse_layer"`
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
	path := m.runtimePath(id)
	if path == "" || !validConfigurationID(id) {
		return failure("not_found", "unknown configuration")
	}
	if host.Features().SharedSupervision && p.Action == "set" && (m.kmonad.Features == nil || !m.kmonad.Features.Control || len(p.Settings.Apps) > 0 || p.Settings.MouseLayer != "") {
		return failure("unsupported_capability", "desktop settings require a direct controlled engine; automatic layers require Linux")
	}
	if f := m.kmonad.Features; f != nil && p.Settings != nil {
		s := p.Settings
		if (!f.Control && (s.Control || s.Persist || s.Statistics || len(s.Apps) > 0 || s.MouseLayer != "")) || s.Persist && !f.StateFile {
			return failure("unsupported_capability", "engine lacks requested control or persistence option")
		}
	}
	env := environmentPreferences(path, id)
	result := settingsResult{Settings: env.engineSettings, ReporterConfigured: len(env.Reporter) > 0}
	focus, mouse := result.ReporterConfigured, result.ReporterConfigured
	if builtin, ok := host.(layerReporter); ok && !focus {
		focus, mouse = builtin.ReporterSources()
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
	if p.Settings == nil {
		err = host.RemoveState(m.settingsPath(id), false)
	} else {
		data, _ := json.Marshal(p.Settings)
		err = writeAtomicPrivateFile(m.settingsPath(id), data, 0600)
		result.Settings = *p.Settings
		result.Override = true
	}
	if err != nil {
		return unavailable
	}
	if s := m.states[path]; s != nil && s.process != nil {
		old := s.process
		s.preferencesChanged = true
		m.reconcile(time.Now())
		current := m.states[path]
		if current == nil || current.process == old || !m.waitForManagedActivation(path, 500*time.Millisecond) {
			if saved == nil {
				err = host.RemoveState(m.settingsPath(id), false)
			} else {
				data, _ := json.Marshal(saved)
				err = writeAtomicPrivateFile(m.settingsPath(id), data, 0600)
			}
			if err != nil {
				return failure("internal", "activation failed and previous settings could not be restored")
			}
			if current != nil {
				current.preferencesChanged = current.process != old
				current.retryAfter = time.Time{}
				if current.preferencesChanged {
					m.reconcile(time.Now())
				}
			}
			return failure("activation_failed", "could not activate settings; restored previous preferences")
		}
	}
	return commandResult{result: result, followUp: noFollowUp}
}
