package manager

import (
	"testing"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func TestKeyboardTreeGroupsByParentAndPreservesMappingIDs(t *testing.T) {
	var devices []discoveredKeyboard
	for _, spec := range []struct{ id, parent, number string }{
		{"first", "port-a", "00"}, {"second", "port-a", "02"},
		{"third", "port-b", "00"}, {"standalone", "", ""},
	} {
		devices = append(devices, discoveredKeyboard{
			device: Device{ID: spec.id, DisplayName: "Identical name"},
			source: platform.KeyboardDevice{Identity: spec.parent, NodePath: spec.number},
		})
	}
	groups := keyboardTree(devices, func(source platform.KeyboardDevice) platform.USBKeyboardParent {
		return platform.USBKeyboardParent{Identity: source.Identity, InterfaceNumber: source.NodePath,
			Interfaces: []platform.USBInterface{{Number: "00"}, {Number: "01"}, {Number: "02"}}}
	})
	if len(groups) != 3 || groups[0].ID == groups[1].ID || groups[2].Interfaces[0].USB != nil {
		t.Fatalf("unexpected parents: %+v", groups)
	}
	children := groups[0].Interfaces
	if len(children) != 3 || children[0].Keyboards[0].ID != "first" ||
		len(children[1].Keyboards) != 0 || children[2].Keyboards[0].ID != "second" {
		t.Fatalf("unexpected interface tree: %+v", children)
	}
}
