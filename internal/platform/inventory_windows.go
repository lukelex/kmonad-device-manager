package platform

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
)

func (defaultSystem) Features() Features {
	return Features{Description: "Windows SetupAPI", Discovery: true, SharedSupervision: true, Identification: true, InputScan: true, Validation: true, Rendering: true, Adoption: true}
}

func (defaultSystem) ListKeyboards() ([]KeyboardDevice, error) {
	// GUID_DEVCLASS_KEYBOARD includes built-in keyboards as well as HID
	// collections. An instance ID identifies a present interface, not a serial.
	class, err := windows.GUIDFromString("{4D36E96B-E325-11CE-BFC1-08002BE10318}")
	if err != nil {
		return nil, err
	}
	set, err := windows.SetupDiGetClassDevsEx(&class, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		return nil, err
	}
	defer set.Close()
	raw := rawKeyboards()
	var devices []KeyboardDevice
	for index := 0; ; index++ {
		info, err := set.EnumDeviceInfo(index)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return devices, nil
		}
		if err != nil {
			return nil, err
		}
		id, err := set.DeviceInstanceID(info)
		if err != nil {
			return nil, err
		}
		name := "Keyboard"
		for _, property := range []windows.SPDRP{windows.SPDRP_FRIENDLYNAME, windows.SPDRP_DEVICEDESC} {
			value, _ := set.DeviceRegistryProperty(info, property)
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				name = text
				break
			}
		}
		device := KeyboardDevice{
			Identity: "pnp:" + strings.ToUpper(id), DisplayName: name,
			Availability: DeviceUnsupported,
		}
		if path := raw[device.Identity]; path != "" {
			device.NodePath = path
			device.Availability = DeviceConnected
		}
		devices = append(devices, device)
	}
}
