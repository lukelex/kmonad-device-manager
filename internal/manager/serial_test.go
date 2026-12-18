package manager

import (
	"errors"
	"strings"
	"testing"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type serialFixture struct {
	platform.System
	devices []platform.KeyboardDevice
}

func (*serialFixture) Supported() bool { return false }
func (*serialFixture) Features() platform.Features {
	return platform.Features{SharedSupervision: true, Discovery: true, Rendering: true, Validation: true, Adoption: true}
}
func (*serialFixture) KMonadForms() platform.KMonadForms {
	return platform.KMonadForms{SerialInput: "iokit-serial", SharedInput: "iokit-name", SharedName: true, Output: "kext"}
}
func (s *serialFixture) ListKeyboards() ([]platform.KeyboardDevice, error) { return s.devices, nil }
func (s *serialFixture) DeviceID(target string) (string, error) {
	if s.KMonadForms().IsBinding(target) {
		return target, nil
	}
	if s.KMonadForms().ScopeID(target) != "" {
		return "shared-session", nil
	}
	return "", errors.New("unknown input")
}
func (s *serialFixture) DeviceAvailability(target string) platform.DeviceAvailability {
	if s.KMonadForms().ScopeID(target) != "" {
		return platform.DeviceConnected
	}
	for _, d := range s.devices {
		if d.Identity == target {
			return d.Availability
		}
	}
	return platform.DeviceDisconnected
}

func serialHost(t *testing.T) *serialFixture {
	t.Helper()
	s := &serialFixture{System: host}
	for _, serial := range []string{`É"001\A`, "002"} {
		target, input, err := s.KMonadForms().SerialBinding("123", "456", serial)
		if err != nil {
			t.Fatal(err)
		}
		s.devices = append(s.devices, platform.KeyboardDevice{Identity: target, IdentityStability: "serial", CaptureInput: input, DisplayName: "Twin", Availability: platform.DeviceConnected})
	}
	host = s
	t.Cleanup(func() { host = s.System })
	return s
}

func TestPortableSerialConfiguration(t *testing.T) {
	s := serialHost(t)
	m := &manager{}
	id := opaqueDeviceID(s.devices[0].Identity)
	model := ManagedConfigurationModel{DeviceID: id, Behavior: "(defsrc a)\n(deflayer base b)"}
	data, result := m.renderManagedConfiguration(model)
	if result.Outcome != ValidationValid || !strings.Contains(string(data), `(iokit-serial 123 456 "É\"001\\A")`) {
		t.Fatalf("%s %+v", data, result)
	}
	target, err := deviceFileFromData(append([]byte("#| (defcfg input (iokit-name)) |#\n"), data...))
	if err != nil || target != s.devices[0].Identity {
		t.Fatalf("%s %v", target, err)
	}
	adopted, err := managedModelFromExternal(data, id)
	if err != nil || adopted.DeviceID != id || adopted.Behavior != model.Behavior {
		t.Fatalf("%+v %v", adopted, err)
	}
	if _, err := managedModelFromExternal(data, opaqueDeviceID(s.devices[1].Identity)); err == nil {
		t.Fatal("adopted wrong device")
	}
	for _, input := range []string{`iokit-registry-id 7`, `iokit-serial 0 456 "x"`, `iokit-serial 123 00 "x"`, `iokit-serial 65536 456 "x"`, `iokit-serial 123 456 ""`, `iokit-serial 123 456 "a" 3`, `iokit-serial 123 456 "\101"`, `iokit-serial 123 456 "x") input (iokit-name`} {
		if _, err := deviceFileFromData([]byte("(defcfg input (" + input + "))")); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	if _, err := sharedInputFromData(data, platform.KMonadForms{SharedInput: "iokit-name"}); err == nil {
		t.Fatal("accepted serial without gate")
	}
	s.devices = s.devices[1:]
	if _, r := m.renderManagedConfiguration(model); r.Outcome == ValidationValid {
		t.Fatal("fell back to same-name sibling")
	}
}
