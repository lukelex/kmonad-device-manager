package platform

import (
	"fmt"
	"strconv"
	"strings"

	"howett.net/plist"
)

// IORegistry entry IDs distinguish same-name interfaces for the lifetime
// of the registry entry only. They are not KMonad capture selectors.
type hidRegistryEntry struct {
	ID                             uint64 `plist:"IORegistryEntryID"`
	Product                        string
	SerialNumber, VirtualHIDDevice any
	Transport                      string
	VendorID, ProductID            uint64
	PrimaryUsagePage, PrimaryUsage uint64
	DeviceUsagePairs               []struct {
		DeviceUsagePage, DeviceUsage uint64
	}
}

func (entry hidRegistryEntry) keyboard() bool {
	// Generic Desktop / Keyboard, including composite devices.
	if entry.PrimaryUsagePage == 1 && entry.PrimaryUsage == 6 {
		return true
	}
	for _, pair := range entry.DeviceUsagePairs {
		if pair.DeviceUsagePage == 1 && pair.DeviceUsage == 6 {
			return true
		}
	}
	return false
}

func registryKeyboards(data []byte) ([]KeyboardDevice, error) {
	return registryBindings(data, KMonadForms{})
}

func registryBindings(data []byte, forms KMonadForms) ([]KeyboardDevice, error) {
	var entries []hidRegistryEntry
	if _, err := plist.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	var devices []KeyboardDevice
	counts := make(map[string]int)
	for _, entry := range entries {
		if !entry.keyboard() {
			continue
		}
		if entry.ID == 0 {
			return nil, fmt.Errorf("keyboard is missing its registry identity")
		}
		name := entry.Product
		if name == "" {
			name = "Keyboard"
		}
		device := KeyboardDevice{
			Virtual:  entry.Transport == "Virtual" || strings.HasPrefix(entry.Product, "Karabiner ") || (entry.VirtualHIDDevice != nil && entry.VirtualHIDDevice != false),
			Identity: "ioreg:" + strconv.FormatUint(entry.ID, 10), DisplayName: name,
			Availability: DeviceUnsupported,
		}
		if entry.VendorID != 0 {
			device.Vendor = fmt.Sprintf("%04x", entry.VendorID)
		}
		if entry.ProductID != 0 {
			device.Product = fmt.Sprintf("%04x", entry.ProductID)
		}
		if serial, ok := entry.SerialNumber.(string); ok && !device.Virtual && entry.VendorID != 0 && entry.ProductID != 0 {
			target, input, err := forms.SerialBinding(strconv.FormatUint(entry.VendorID, 10), strconv.FormatUint(entry.ProductID, 10), serial)
			if err == nil {
				device.FallbackIdentity, device.Identity = device.Identity, target
				device.IdentityStability, device.CaptureInput = "serial", input
				counts[target]++
			}
		}
		devices = append(devices, device)
	}
	for i := range devices {
		d := &devices[i]
		if counts[d.Identity] > 1 {
			d.Identity, d.FallbackIdentity = d.FallbackIdentity, ""
			d.IdentityStability, d.CaptureInput = "", ""
		}
	}
	return devices, nil
}
