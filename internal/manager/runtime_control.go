package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

type runtimeStatus struct {
	AvailableLayers []string `json:"available_layers,omitempty"`
	Base            string   `json:"base"`
	Layers          []string `json:"layers"`
	LockedLayers    []string `json:"lockedLayers"`
	KeyLock         string   `json:"keyLock"`
	Recording       bool     `json:"recording"`
	TermOffset      int      `json:"termOffset"`
}

type runtimeParams struct {
	ConfigurationID string `json:"configuration_id"`
	Action          string `json:"action"`
	Value           string `json:"value,omitempty"`
}

func (p runtimeParams) line() string {
	if p.ConfigurationID == "" {
		return ""
	}
	switch p.Action {
	case "status", "layers":
		if p.Value == "" {
			return p.Action
		}
	case "base", "toggle-lock", "lock", "unlock":
		if len(p.Value) > 0 && len(p.Value) <= 256 && !strings.ContainsAny(p.Value, "\x00\r\n") && strings.TrimSpace(p.Value) == p.Value {
			return p.Action + " " + p.Value
		}
	case "term":
		if n, err := strconv.Atoi(p.Value); err == nil && n >= -60000 && n <= 60000 {
			return "term " + strconv.Itoa(n)
		}
	}
	return ""
}

func runtimeCLI(args []string, jsonOutput bool) int {
	if len(args) >= 2 && len(args) <= 3 {
		p := runtimeParams{Action: args[0], ConfigurationID: args[1]}
		if len(args) == 3 {
			p.Value = args[2]
		}
		if p.line() != "" && (len(args) == 2) == (p.Action == "status" || p.Action == "layers") {
			data, failure, err := requestManagerAPI("runtime.control", p)
			if clientFailed(jsonOutput, failure, err) {
				return 1
			}
			if jsonOutput {
				return printJSON(data)
			}
			var s runtimeStatus
			if err := json.Unmarshal(data, &s); err != nil {
				return invalidResponse(jsonOutput, err)
			}
			if p.Action == "layers" {
				for _, name := range s.AvailableLayers {
					fmt.Println(name)
				}
				return 0
			}
			fmt.Printf("Base: %s\nLayers: %v\nLocked layers: %v\nKey lock: %s\nRecording: %t\nTapping-term offset: %d ms\n", s.Base, s.Layers, s.LockedLayers, s.KeyLock, s.Recording, s.TermOffset)
			return 0
		}
	}
	return usageFailure(jsonOutput, "expected runtime status/layers ID, base/lock/unlock/toggle-lock ID LAYER or term ID OFFSET (-60000 to 60000)")
}

// Only inspect top-level declarations in the validated snapshot. Never
// infer a layer from a comment, quoted string or unsaved source edit.
func declaredLayers(data []byte) []string {
	var names []string
	depth, position := 0, 0
	layer := false
	err := scanNative(data, true, func(kind byte, word []byte, _ string) bool {
		switch kind {
		case '(':
			depth++
			if depth == 1 {
				position = 0
				layer = false
			}
		case ')':
			depth--
		default:
			if depth == 1 {
				position++
				if position == 1 {
					layer = kind == 's' && string(word) == "deflayer"
				} else if position == 2 && layer && kind == 's' {
					names = append(names, string(word))
				}
			}
		}
		return false
	})
	if err != nil || depth != 0 {
		return nil
	}
	return names
}

// The controller serializes the observation and conditional toggle. Physical
// bindings can still change a lock between replies, so verify the outcome.
func (c *controller) runtimeRequest(line string, request func(string) (engineReply, bool)) (engineReply, bool) {
	action, value, _ := strings.Cut(line, " ")
	switch action {
	case "layers":
		if len(c.layers) == 0 {
			return engineReply{}, true
		}
		r, ok := request("status")
		r.Status.AvailableLayers = c.layers
		return r, ok
	case "lock", "unlock":
		if len(c.layers) > 0 && !slices.Contains(c.layers, value) {
			return engineReply{}, true
		}
		want := action == "lock"
		r, ok := request("status")
		if !ok || !r.OK || slices.Contains(r.Status.LockedLayers, value) == want {
			return r, ok
		}
		r, ok = request("toggle-lock " + value)
		if r.OK && slices.Contains(r.Status.LockedLayers, value) != want {
			r.OK = false
		}
		return r, ok
	default:
		return request(line)
	}
}

type engineCall struct {
	line     string
	response chan engineReply
}

func (m *manager) runtimePath(id string) string {
	if cfg, ok := m.managedConfigs[id]; ok {
		return m.managedConfigurationPath(cfg)
	}
	return m.externalConfigs[id].Path
}

func (m *manager) runtimeTarget(raw json.RawMessage) commandResult {
	var p runtimeParams
	if json.Unmarshal(raw, &p) != nil || p.line() == "" {
		return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid runtime action, configuration_id or value"}}
	}
	s := m.states[m.runtimePath(p.ConfigurationID)]
	if s == nil || s.process == nil || s.process.control == nil {
		return commandResult{err: &apiError{Code: "unavailable", Message: "configuration is stopped or lacks runtime control"}}
	}
	return commandResult{result: runtimeTarget{s.process.control, p.line()}, followUp: noFollowUp}
}

type runtimeTarget struct {
	control *controller
	line    string
}

// Wait on the API goroutine, outside the owner loop. Never retry a toggle.
func (t runtimeTarget) execute(parent context.Context) commandResult {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	call := engineCall{t.line, make(chan engineReply, 1)}
	select {
	case t.control.calls <- call:
		select {
		case r := <-call.response:
			if r.OK {
				return commandResult{result: r.Status}
			}
			return commandResult{err: &apiError{Code: "engine_rejected", Message: "KMonad rejected the command or closed the control pipe"}}
		case <-ctx.Done():
		}
	case <-ctx.Done():
	}
	return commandResult{err: &apiError{Code: "deadline_exceeded", Message: "check runtime status before retrying; command outcome unknown"}}
}

// Only immutable samples cross the control/owner boundary. Coalesce wakeups
// when reconciliation is busy so the engine's output pipe keeps draining.
func (c *controller) updateStatus(s runtimeStatus) {
	if reflect.DeepEqual(c.latest.Load(), &s) {
		return
	}
	c.latest.Store(&s)
	select {
	case c.updates <- struct{}{}:
	default:
	}
}

func (m *manager) publishRuntime() {
	var next map[string]*runtimeStatus
	for path, state := range m.states {
		if state.process == nil || state.process.control == nil || state.process.control.failed.Load() {
			continue
		}
		sample := state.process.control.latest.Load()
		if sample == nil {
			continue
		}
		if next == nil {
			next = map[string]*runtimeStatus{}
		}
		id := m.engineID(path)
		next[id] = sample
		if !reflect.DeepEqual(m.live[id], sample) {
			m.publishEvent(EventConfigurationRuntimeChanged, ResourceRef{Kind: ResourceConfiguration, ID: id}, ReasonRuntimeRunning, map[string]any{"runtime": sample})
		}
	}
	for id := range m.live {
		if next[id] == nil {
			m.publishEvent(EventConfigurationRuntimeChanged, ResourceRef{Kind: ResourceConfiguration, ID: id}, ReasonRuntimeProcessExited, map[string]any{"runtime": nil})
		}
	}
	m.live = next
}
func printRuntime(samples map[string]*runtimeStatus) {
	for id, s := range samples {
		fmt.Printf("%s base=%q layers=%q locks=%q keyLock=%s recording=%t offset=%dms\n", id, s.Base, s.Layers, s.LockedLayers, s.KeyLock, s.Recording, s.TermOffset)
	}
}
