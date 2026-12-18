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
	return []ReadinessCheck{{Ready: true, Summary: "Native keyboard inventory available; shared input: " + s.KMonadForms().SharedInput}}
}

// A shared source is never a physical device ID. Use one collision domain
// per session, including named sources, so a reload cannot race a global grab.
func (s defaultSystem) DeviceID(target string) (string, error) {
	if observable(target) {
		return target, nil
	}
	form := s.KMonadForms().SharedInput
	if target == form || (form == "iokit-name" && strings.HasPrefix(target, form+":") && len(target) > len(form)+1) {
		return "shared-session", nil
	}
	return "", errors.New("not a shared keyboard source")
}

func (s defaultSystem) DeviceAvailability(target string) DeviceAvailability {
	if observable(target) {
		devices, err := s.ListKeyboards()
		if err != nil {
			return DeviceInaccessible
		}
		for _, d := range devices {
			if d.NodePath == target {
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
		if device.DisplayName == name {
			return DeviceConnected
		}
	}
	return DeviceDisconnected
}
