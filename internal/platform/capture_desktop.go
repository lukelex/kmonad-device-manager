//go:build darwin || windows

package platform

import (
	"errors"
	"strings"
)

func (s defaultSystem) Readiness() []ReadinessCheck {
	_, err := s.ListKeyboards()
	if err != nil {
		return []ReadinessCheck{{Summary: "Native keyboard discovery failed: " + err.Error()}}
	}
	return append([]ReadinessCheck{{Ready: true, Summary: "Native keyboard inventory available; shared input: " + s.KMonadForms().SharedInput}}, captureChecks()...)
}

// A shared source is never a physical device ID. Use one collision domain
// per session, including named sources, so a reload cannot race a global grab.
func (s defaultSystem) DeviceID(target string) (string, error) {
	if observable(target) || s.KMonadForms().IsBinding(target) {
		return target, nil
	}
	if s.KMonadForms().ScopeID(target) != "" {
		return "shared-session", nil
	}
	return "", errors.New("not a shared keyboard source")
}

func (s defaultSystem) DeviceAvailability(target string) DeviceAvailability {
	if observable(target) || s.KMonadForms().IsBinding(target) {
		devices, err := s.ListKeyboards()
		if err != nil {
			return DeviceInaccessible
		}
		for _, d := range devices {
			if d.NodePath == target || d.Identity == target {
				return d.Availability
			}
		}
		return DeviceDisconnected
	}
	if _, err := s.DeviceID(target); err != nil {
		return DeviceUnsupported
	}
	_, name, named := strings.Cut(target, ":")
	if !named {
		return DeviceConnected
	}
	devices, err := s.ListKeyboards()
	if err != nil {
		return DeviceInaccessible
	}
	for _, device := range devices {
		if !device.Virtual && device.DisplayName == name {
			return DeviceConnected
		}
	}
	return DeviceDisconnected
}
