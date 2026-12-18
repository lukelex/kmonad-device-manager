package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

// renderManagedConfiguration resolves an opaque device ID and produces the
// complete platform-owned defcfg. Its output is internal: callers must still
// validate it and decide whether to persist or run it.
func (m *manager) renderManagedConfiguration(model ManagedConfigurationModel) ([]byte, ValidationResult) {
	content, _, result := m.renderManagedConfigurationWithSourceMap(model)
	return content, result
}

// renderManagedConfigurationWithSourceMap keeps submitted behavior bytes intact
// so validator coordinates can be translated without exposing defcfg offsets.
func (m *manager) renderManagedConfigurationWithSourceMap(model ManagedConfigurationModel) ([]byte, behaviorSourceMap, ValidationResult) {
	if model.DeviceID == "" {
		return nil, behaviorSourceMap{}, renderRejected(ReasonConfigurationRevisionStale, "a device ID is required", "Select a currently discovered keyboard.", nil)
	}
	if containsManagerOwnedConfiguration(model.Behavior) {
		return nil, behaviorSourceMap{}, renderRejected(ReasonCandidateUnsupported, "behavior must not declare manager-owned KMonad configuration", "Remove defcfg and input/output forms; the manager renders them.", nil)
	}
	if host.Features().SharedSupervision && (host.KMonadForms().SerialInput == "" || strings.HasPrefix(model.DeviceID, "scope:")) {
		defcfg, err := host.KMonadForms().SharedDefcfg(model.DeviceID)
		if err != nil {
			return nil, behaviorSourceMap{}, renderRejected(ReasonCandidateUnsupported, "this backend cannot target one physical keyboard", "Select an explicit shared capture scope instead of a physical device ID.", nil)
		}
		return renderedBehavior(defcfg, model.Behavior)
	}
	m.refreshDevices()
	device, known := m.devices[model.DeviceID]
	if !known {
		return nil, behaviorSourceMap{}, renderRejected(ReasonConfigurationRevisionStale, "the selected device is no longer known", "Refresh devices and select a current keyboard.", &ResourceRef{Kind: ResourceDevice, ID: model.DeviceID})
	}
	if device.Role == DeviceRoleManagerOutput {
		return nil, behaviorSourceMap{}, renderRejected(ReasonDeviceManagerOutput, "the selected device is a manager-owned virtual output", "Select a physical keyboard input.", &ResourceRef{Kind: ResourceDevice, ID: model.DeviceID})
	}
	if device.Availability != DeviceConnected {
		return nil, behaviorSourceMap{}, renderBlocked(device.ReasonCode, device.Reason, "Reconnect or fix access to the selected keyboard, then retry.", model.DeviceID)
	}
	discovered, err := discoverKeyboardDevices()
	if err != nil {
		return nil, behaviorSourceMap{}, renderBlocked(ReasonDependencyUnavailable, "keyboard discovery is unavailable", "Retry after keyboard discovery is available.", model.DeviceID)
	}
	matches := make([]discoveredKeyboard, 0, 1)
	for _, candidate := range discovered {
		if candidate.device.ID == model.DeviceID {
			matches = append(matches, candidate)
		}
	}
	if len(matches) == 0 {
		return nil, behaviorSourceMap{}, renderRejected(ReasonConfigurationRevisionStale, "the selected device changed before it could be resolved", "Refresh devices and select the keyboard again.", &ResourceRef{Kind: ResourceDevice, ID: model.DeviceID})
	}
	if len(matches) != 1 {
		return nil, behaviorSourceMap{}, renderBlocked(ReasonDeviceIdentityAmbiguous, "the selected device resolves to multiple input interfaces", "Disconnect duplicate devices or select an unambiguous keyboard.", model.DeviceID)
	}
	if forms := host.KMonadForms(); forms.SerialInput != "" {
		defcfg, err := forms.BindingDefcfg(matches[0].source)
		if err != nil {
			return nil, behaviorSourceMap{}, renderBlocked(ReasonDeviceIdentityAmbiguous, "no unique keyboard serial", "Use a keyboard with a verified unique serial.", model.DeviceID)
		}
		return renderedBehavior(defcfg, model.Behavior)
	}
	defcfg, err := host.RenderKMonadDefcfg(matches[0].nodePath, managedOutputName(model.DeviceID))
	if err != nil {
		if errors.Is(err, platform.ErrKMonadOutputUnavailable) {
			return nil, behaviorSourceMap{}, renderBlocked(ReasonPlatformUnsupported, "the active platform backend cannot render a manager-owned KMonad output", "Use a platform backend with KMonad output support, then retry.", model.DeviceID)
		}
		return nil, behaviorSourceMap{}, renderBlocked(ReasonDeviceInaccessible, "the selected device cannot be rendered as a KMonad input/output configuration", "Check device access, then retry.", model.DeviceID)
	}
	return renderedBehavior(defcfg, model.Behavior)
}

func renderedBehavior(defcfg, behavior string) ([]byte, behaviorSourceMap, ValidationResult) {
	content := defcfg + "\n"
	behaviorStart := len(content)
	if behavior != "" {
		content += behavior + "\n"
	}
	return []byte(content), newBehaviorSourceMap([]byte(behavior), behaviorStart), ValidationResult{Outcome: ValidationValid, ReasonCode: ReasonValidationSucceeded, Reason: "input resolved and manager-owned input/output rendered"}
}

func containsManagerOwnedConfiguration(behavior string) bool {
	forms := host.KMonadForms()
	found := false
	err := scanConfig(behavior, func(kind byte, symbol string, _ string) bool {
		if kind == 's' && (symbol == "defcfg" || forms.Owns(symbol)) {
			found = true
		}
		return found
	})
	if err != nil {
		for _, name := range []string{"(defcfg", forms.ExactInput, forms.SerialInput, forms.SharedInput, forms.Output} {
			if name != "" && strings.Contains(behavior, name) {
				return true
			}
		}
	}
	return found
}

const managedOutputPrefix = "kmonad-device-manager-"

func managedOutputName(deviceID string) string {
	// Use a bounded digest of the opaque manager ID. It is stable across model
	// updates, unique enough for independently supervised devices, and does not
	// disclose the private input node to KMonad's virtual-device name.
	digest := sha256.Sum256([]byte(deviceID))
	var name [len(managedOutputPrefix) + 16]byte
	copy(name[:], managedOutputPrefix)
	hex.Encode(name[len(managedOutputPrefix):], digest[:8])
	return string(name[:])
}

func renderRejected(code ReasonCode, reason, remediation string, resource *ResourceRef) ValidationResult {
	return ValidationResult{Outcome: ValidationRejected, ReasonCode: code, Reason: reason, Diagnostics: []Diagnostic{{
		ID: "configuration.render", Severity: DiagnosticError, ReasonCode: code, Summary: reason, Remediation: remediation, Resource: resource,
	}}}
}

func renderBlocked(code ReasonCode, reason, remediation, deviceID string) ValidationResult {
	return ValidationResult{Outcome: ValidationBlocked, ReasonCode: code, Reason: reason, Diagnostics: []Diagnostic{{
		ID: "device.resolution", Severity: DiagnosticTemporary, ReasonCode: code, Summary: reason, Remediation: remediation,
		Resource: &ResourceRef{Kind: ResourceDevice, ID: deviceID},
	}}}
}
