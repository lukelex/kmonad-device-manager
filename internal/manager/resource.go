package manager

import (
	"encoding/json"
	"fmt"
)

func init() {
	commandHelp = append(commandHelp,
		describe("device get", "device get DEVICE_ID", "Inspect one keyboard through the running manager.", "Returns device with identity, availability and mappings.", "device get dev_123", "DEVICE_ID", "Opaque ID from device list."),
		describe("config get", "config get CONFIGURATION_ID", "Inspect one external or managed configuration.", "Returns configuration with runtime and revisions.", "config get cfg_123", "CONFIGURATION_ID", "Opaque ID from config list."))
}

func (m *manager) getResource(method string, raw json.RawMessage) commandResult {
	var params struct {
		DeviceID        string `json:"device_id"`
		ConfigurationID string `json:"configuration_id"`
	}
	if json.Unmarshal(raw, &params) != nil || (method == "device.get" && params.DeviceID == "") || (method != "device.get" && params.ConfigurationID == "") {
		return commandResult{err: &apiError{Code: "invalid_request", Message: "resource ID is required"}}
	}
	if method == "device.get" {
		m.refreshDevices()
		for _, d := range m.deviceList() {
			if d.ID == params.DeviceID {
				return commandResult{result: map[string]Device{"device": d}, followUp: noFollowUp}
			}
		}
	} else {
		id := params.ConfigurationID
		if method == "configuration.model.get" || method == "configuration.history" {
			c, ok := m.managedConfigs[id]
			if !ok {
				return commandResult{err: &apiError{Code: "not_found", Message: "managed configuration does not exist"}}
			}
			if method == "configuration.history" {
				current, _ := revisionOf(c)
				return commandResult{result: revisionHistory{c.Revision, append([]revisionRecord{current}, c.History...)}, followUp: noFollowUp}
			}
			if !m.managedConfigurationIntact(c) {
				return commandResult{err: &apiError{Code: "configuration_changed", Message: "stored mapping is no longer intact"}}
			}
			result := boundedContentResult(modelResult{id, c.Revision, c.Model})
			result.followUp = noFollowUp
			return result
		}
		m.refreshInventory()
		if c, ok := m.managedConfigs[id]; ok {
			return commandResult{result: map[string]Configuration{"configuration": m.managedConfigurationResource(c, m.latestConfigurationOperations()[id])}, followUp: noFollowUp}
		}
		if c, ok := m.externalConfigs[id]; ok {
			return commandResult{result: map[string]Configuration{"configuration": m.externalConfigurationResource(c)}, followUp: noFollowUp}
		}
	}
	return commandResult{err: &apiError{Code: "not_found", Message: "resource does not exist"}}
}

func getResourceCLI(args []string, jsonOutput bool) int {
	if len(args) != 3 || args[2] == "" {
		return usageFailure(jsonOutput, "expected one resource ID")
	}
	method, key := "configuration.get", "configuration_id"
	if args[0] == "device" {
		method, key = "device.get", "device_id"
	}
	data, failure, err := requestManagerAPI(method, map[string]string{key: args[2]})
	if clientFailed(jsonOutput, failure, err) {
		return 1
	}
	if jsonOutput {
		return printJSON(data)
	}
	var result struct {
		Device        Device        `json:"device"`
		Configuration Configuration `json:"configuration"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return invalidResponse(false, err)
	}
	if method == "device.get" {
		d := result.Device
		fmt.Printf("ID: %s\nNAME: %s\nAVAILABILITY: %s\nREASON: %s\n", d.ID, d.DisplayName, d.Availability, d.Reason)
	} else {
		c := result.Configuration
		fmt.Printf("ID: %s\nNAME: %s\nOWNERSHIP: %s\nENABLED: %t\nDESIRED: %d\nACTIVE: %d\nCONTENT: %d\nSTATE: %s\n", c.ID, c.Name, c.Ownership, c.Enabled, c.DesiredRevision, c.ActiveRevision, c.ContentRevision, c.Runtime.Phase)
	}
	return 0
}

type modelResult struct {
	ConfigurationID string                    `json:"configuration_id"`
	Revision        uint64                    `json:"revision"`
	Model           ManagedConfigurationModel `json:"model"`
}

func init() {
	commandHelp = append(commandHelp, describe("config model", "config model CONFIGURATION_ID", "Read the editable managed model. Without --json the output is directly usable as MODEL_FILE.", "Returns configuration_id, revision and model containing device_id and behavior.", "config model cfg_123", "CONFIGURATION_ID", "Managed ID from config list."))
}
func modelCLI(args []string, jsonOutput bool) int {
	if len(args) != 2 {
		return usageFailure(jsonOutput, "config model requires CONFIGURATION_ID")
	}
	result, code := readCurrentModel(args[1], jsonOutput)
	if code != 0 {
		return code
	}
	if jsonOutput {
		return printJSON(result)
	}
	return printJSON(result.Model)
}
func readCurrentModel(id string, jsonOutput bool) (modelResult, int) {
	var result modelResult
	data, failure, err := requestManagerAPI("configuration.model.get", map[string]string{"configuration_id": id})
	if clientFailed(jsonOutput, failure, err) {
		return result, 1
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result, invalidResponse(jsonOutput, err)
	}
	return result, 0
}

func init() {
	commandHelp = append(commandHelp, describe("config diff", "config diff CONFIGURATION_ID MODEL_FILE", "Compare the submitted device and behavior with an intact managed model without applying or validating. An empty change list means identical models.", "Returns revision and changes, each with field, before and after.", "config diff cfg_123 edited.json", "CONFIGURATION_ID", "Managed ID from config list.", "MODEL_FILE", "JSON model file or - for standard input."))
}

type modelChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

func diffCLI(args []string, jsonOutput bool) int {
	if len(args) != 3 {
		return usageFailure(jsonOutput, "config diff requires CONFIGURATION_ID MODEL_FILE")
	}
	candidate, code := readManagedModelCLI(args[2], jsonOutput)
	if code != 0 {
		return code
	}
	current, code := readCurrentModel(args[1], jsonOutput)
	if code != 0 {
		return code
	}
	changes := []modelChange{}
	for _, c := range []modelChange{{"device_id", current.Model.DeviceID, candidate.DeviceID}, {"behavior", current.Model.Behavior, candidate.Behavior}} {
		if c.Before != c.After {
			changes = append(changes, c)
		}
	}
	if jsonOutput {
		return printJSON(map[string]any{"revision": current.Revision, "changes": changes})
	}
	fmt.Printf("REVISION: %d\n", current.Revision)
	for _, c := range changes {
		fmt.Printf("- %s: %q\n+ %s: %q\n", c.Field, c.Before, c.Field, c.After)
	}
	return 0
}
