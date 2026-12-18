package platform

import "testing"

func TestPortablePhysicalKeys(t *testing.T) {
	for _, tc := range []struct {
		key             KeyCode
		usage, makeCode uint16
		prefix          byte
	}{
		{KeyA, 4, 0x1e, 0},
		{KeyEnter, 0x28, 0x1c, 0}, {KeyKpEnter, 0x58, 0x1c, 0xe0},
		{KeyLeftCtrl, 0xe0, 0x1d, 0}, {KeyRightCtrl, 0xe4, 0x1d, 0xe0},
		{KeyKp8, 0x60, 0x48, 0}, {KeyUp, 0x52, 0x48, 0xe0},
		{Key102ND, 0x64, 0x56, 0}, {KeyRightMeta, 0xe7, 0x5c, 0xe0},
	} {
		hid, hOK := HIDKey(7, tc.usage)
		scan, sOK := ScanCodeKey(tc.makeCode, tc.prefix)
		if !hOK || !sOK || hid != tc.key || scan != tc.key {
			t.Errorf("key %d: HID=%d scan=%d", tc.key, hid, scan)
		}
	}
	if _, ok := HIDKey(0x0c, 4); ok {
		t.Error("consumer usage aliased to keyboard")
	}
	if _, ok := ScanCodeKey(0x2a, 0xe0); ok {
		t.Error("synthetic Print Screen prefix became a shift press")
	}
}
