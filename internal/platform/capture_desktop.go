//go:build darwin || windows

package platform

import (
	"errors"
	"strings"
)

// A shared source is never a physical device ID. Use one collision domain
// per session, including named sources, so a reload cannot race a global grab.
func (s defaultSystem) DeviceID(target string) (string, error) {
	form := s.KMonadForms().SharedInput
	if target == form || (form == "iokit-name" && strings.HasPrefix(target, form+":") && len(target) > len(form)+1) {
		return "shared-session", nil
	}
	return "", errors.New("not a shared keyboard source")
}

func (s defaultSystem) DeviceAvailability(target string) DeviceAvailability {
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
