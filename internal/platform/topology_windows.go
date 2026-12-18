package platform

import (
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	configManager = windows.NewLazySystemDLL("cfgmgr32.dll")
	locateNode    = configManager.NewProc("CM_Locate_DevNodeW")
	parentNode    = configManager.NewProc("CM_Get_Parent")
	nodeID        = configManager.NewProc("CM_Get_Device_IDW")
)

func (defaultSystem) KeyboardParent(device KeyboardDevice) USBKeyboardParent {
	instance, ok := strings.CutPrefix(device.Identity, "pnp:")
	if !ok {
		return USBKeyboardParent{}
	}
	name, err := windows.UTF16PtrFromString(instance)
	if err != nil {
		return USBKeyboardParent{}
	}
	var node uint32
	if r, _, _ := locateNode.Call(uintptr(unsafe.Pointer(&node)), uintptr(unsafe.Pointer(name)), 0); r != 0 {
		return USBKeyboardParent{}
	}
	// A composite keyboard's MI_nn node is the interface, not the unit.
	// Stop at the first USB device rather than coalescing a whole hub.
	number := ""
	for range 16 {
		if r, _, _ := parentNode.Call(uintptr(unsafe.Pointer(&node)), uintptr(node), 0); r != 0 {
			break
		}
		var buf [201]uint16
		if r, _, _ := nodeID.Call(uintptr(node), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0); r != 0 {
			break
		}
		id := strings.ToUpper(windows.UTF16ToString(buf[:]))
		if !strings.HasPrefix(id, `USB\VID_`) {
			continue
		}
		parts := strings.Split(id, `\`)
		if len(parts) != 3 {
			break
		}
		if _, mi, found := strings.Cut(parts[1], "&MI_"); found {
			if _, err := strconv.ParseUint(mi, 16, 8); err != nil || len(mi) != 2 {
				break
			}
			number = strings.ToLower(mi)
			continue
		}
		return USBKeyboardParent{Identity: id, InterfaceNumber: number}
	}
	return USBKeyboardParent{}
}
