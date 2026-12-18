package platform

import (
	"encoding/json"
	"strings"
	"testing"

	"howett.net/plist"
)

func TestPortableSerialBindings(t *testing.T) {
	forms := KMonadForms{SerialInput: "iokit-serial", Output: "kext"}
	entry := hidRegistryEntry{ID: 1, PrimaryUsagePage: 1, PrimaryUsage: 6, VendorID: 123, ProductID: 456, SerialNumber: `É"001\A`, Product: "Identical"}
	scan := func(entries ...hidRegistryEntry) []KeyboardDevice {
		t.Helper()
		for i := range entries {
			if entries[i].VirtualHIDDevice == nil {
				entries[i].VirtualHIDDevice = false
			}
		}
		data, err := plist.Marshal(entries, plist.XMLFormat)
		if err != nil {
			t.Fatal(err)
		}
		got, err := registryBindings(data, forms)
		if err != nil || len(got) != len(entries) {
			t.Fatalf("inventory %v %v", got, err)
		}
		return got
	}
	first := scan(entry)[0]
	cfg, err := forms.BindingDefcfg(first)
	if err != nil || !strings.Contains(cfg, `(iokit-serial 123 456 "É\"001\\A")`) {
		t.Fatalf("%q %v", cfg, err)
	}
	data, _ := json.Marshal(first)
	if strings.Contains(string(data), "001") && strings.Contains(string(data), "É") {
		t.Fatal("exposed private selector")
	}
	entry.ID = 42
	if other := scan(entry)[0]; other.Identity != first.Identity || other.FallbackIdentity != "ioreg:42" {
		t.Fatal("lost serial on reconnect")
	}
	twin := entry
	twin.ID = 2
	duplicates := scan(entry, twin)
	for _, d := range duplicates {
		if _, err := forms.BindingDefcfg(d); err == nil || forms.IsBinding(d.Identity) {
			t.Fatal("ambiguous serial accepted")
		}
	}
	state := t.TempDir()
	if err := quarantineBindings(state, duplicates); err != nil {
		t.Fatal(err)
	}
	survivor := scan(twin)
	if err := quarantineBindings(state, survivor); err != nil || survivor[0].Identity != "ioreg:2" || survivor[0].CaptureInput != "" {
		t.Fatalf("silently selected survivor: %v %v", survivor, err)
	}
	twin.SerialNumber = "other"
	if pair := scan(entry, twin); pair[0].Identity == pair[1].Identity || pair[0].Identity != first.Identity {
		t.Fatal("distinct keyboards collapsed")
	}
	for _, v := range []any{"", "  ", strings.Repeat("x", 1024), uint64(7)} {
		entry.SerialNumber = v
		if forms.IsBinding(scan(entry)[0].Identity) {
			t.Fatalf("accepted %v", v)
		}
	}
	twin.VirtualHIDDevice = true
	if forms.IsBinding(scan(twin)[0].Identity) {
		t.Fatal("virtual device is selectable")
	}
}
