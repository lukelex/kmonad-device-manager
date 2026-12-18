package platform

import (
	"testing"
	"unsafe"
)

func TestPortableRawKeyboardIdentity(t *testing.T) {
	a := instanceIdentity(`\\?\HID#VID_1234&PID_1234#first#{GUID}`)
	b := instanceIdentity(`\\?\HID#VID_1234&PID_1234#second#{GUID}`)
	if a != `pnp:HID\VID_1234&PID_1234\FIRST` || a == b || instanceIdentity("missing") == a {
		t.Fatalf("invalid instance mapping %q %q", a, b)
	}
	if unsafe.Sizeof(hidCapabilities{}) != 64 || unsafe.Sizeof(buttonCapability{}) != 72 {
		t.Fatal("HID descriptor layout does not match hidpi.h")
	}
}
