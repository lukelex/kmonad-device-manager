package platform

import (
	"fmt"
	"strconv"

	"howett.net/plist"
)

// IORegistry entry IDs distinguish same-name interfaces for the lifetime
// of the registry entry only. They are not KMonad capture selectors.
type hidRegistryEntry struct {
	ID                             uint64 `plist:"IORegistryEntryID"`
	Product                        string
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
	var entries []hidRegistryEntry
	if _, err := plist.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	var devices []KeyboardDevice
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
			Virtual:  entry.Transport == "Virtual",
			Identity: "ioreg:" + strconv.FormatUint(entry.ID, 10), DisplayName: name,
			Availability: DeviceUnsupported,
		}
		if entry.VendorID != 0 {
			device.Vendor = fmt.Sprintf("%04x", entry.VendorID)
		}
		if entry.ProductID != 0 {
			device.Product = fmt.Sprintf("%04x", entry.ProductID)
		}
		devices = append(devices, device)
	}
	return devices, nil
}
