package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type runtimeStatus struct {
	Base         string   `json:"base"`
	Layers       []string `json:"layers"`
	LockedLayers []string `json:"lockedLayers"`
	KeyLock      string   `json:"keyLock"`
	Recording    bool     `json:"recording"`
	TermOffset   int      `json:"termOffset"`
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
	case "status":
		if p.Value == "" {
			return "status"
		}
	case "base", "toggle-lock":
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
		if p.line() != "" && (len(args) == 2) == (p.Action == "status") {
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
			fmt.Printf("Base: %s\nLayers: %v\nLocked layers: %v\nKey lock: %s\nRecording: %t\nTapping-term offset: %d ms\n", s.Base, s.Layers, s.LockedLayers, s.KeyLock, s.Recording, s.TermOffset)
			return 0
		}
	}
	return usageFailure(jsonOutput, "expected runtime status ID, base ID LAYER, toggle-lock ID LAYER or term ID OFFSET (-60000 to 60000)")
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
		return commandResult{err: &apiError{Code: "unavailable", Message: "configuration is stopped or lacks Linux runtime control"}}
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
