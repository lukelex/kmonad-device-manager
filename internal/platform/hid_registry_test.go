package platform

import "testing"

func TestPortableHIDRegistry(t *testing.T) {
	data := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><array>
<dict><key>IORegistryEntryID</key><integer>123</integer>
<key>Product</key><string>Keyboard</string>
<key>PrimaryUsagePage</key><integer>1</integer><key>PrimaryUsage</key><integer>6</integer></dict>
<dict><key>IORegistryEntryID</key><integer>124</integer>
<key>Product</key><string>Keyboard</string>
<key>DeviceUsagePairs</key><array><dict><key>DeviceUsagePage</key><integer>1</integer>
<key>DeviceUsage</key><integer>6</integer></dict></array></dict>
<dict><key>PrimaryUsagePage</key><integer>1</integer><key>PrimaryUsage</key><integer>2</integer></dict>
</array></plist>`)
	devices, err := registryKeyboards(data)
	if err != nil || len(devices) != 2 || devices[0].Identity == devices[1].Identity {
		t.Fatalf("keyboard and composite device: %+v, %v", devices, err)
	}
	if _, err := registryKeyboards([]byte("invalid registry data")); err == nil {
		t.Fatal("malformed inventory looked like a successful scan")
	}
}
