package platform

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	rawList           = user32.NewProc("GetRawInputDeviceList")
	rawInfo           = user32.NewProc("GetRawInputDeviceInfoW")
	registerInput     = user32.NewProc("RegisterRawInputDevices")
	readInput         = user32.NewProc("GetRawInputData")
	createWindow      = user32.NewProc("CreateWindowExW")
	destroyWindow     = user32.NewProc("DestroyWindow")
	peekMessage       = user32.NewProc("PeekMessageW")
	defaultWindowProc = user32.NewProc("DefWindowProcW")
	hidLibrary        = windows.NewLazySystemDLL("hid.dll")
	hidCaps           = hidLibrary.NewProc("HidP_GetCaps")
	hidButtons        = hidLibrary.NewProc("HidP_GetButtonCaps")
	rawProbe          sync.Mutex
)

const (
	ridiName        = 0x20000007
	ridiDescriptor  = 0x20000005
	rawKeyboardType = 1
)

type rawDevice struct {
	handle uintptr
	kind   uint32
}
type rawRegistration struct {
	page, usage uint16
	flags       uint32
	window      uintptr
}
type inputMessage struct {
	window         uintptr
	id             uint32
	wparam, lparam uintptr
	timestamp      uint32
	x, y           int32
	private        uint32
}
type rawHeader struct {
	kind, size     uint32
	device, wparam uintptr
}
type rawKeyboard struct {
	header                          rawHeader
	makeCode, flags, reserved, vkey uint16
	message, extra                  uint32
}

func rawDeviceName(h uintptr) string {
	var n uint32
	if r, _, _ := rawInfo.Call(h, ridiName, 0, uintptr(unsafe.Pointer(&n))); uint32(r) != 0 || n < 2 || n > 32768 {
		return ""
	}
	name := make([]uint16, n)
	if r, _, _ := rawInfo.Call(h, ridiName, uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&n))); uint32(r) == ^uint32(0) {
		return ""
	}
	return windows.UTF16ToString(name)
}

// Raw Input names are interface paths, not SetupAPI instance IDs. Match
// all components up to the interface-class GUID. Never match by VID/PID.
func instanceIdentity(path string) string {
	path = strings.ToUpper(path)
	name, ok := strings.CutPrefix(path, `\\?\`)
	if !ok {
		return ""
	}
	id, _, ok := strings.Cut(name, "#{")
	if !ok || strings.Count(id, "#") != 2 {
		return ""
	}
	return "pnp:" + strings.ReplaceAll(id, "#", `\`)
}

func rawKeyboards() map[string]string {
	var count uint32
	size := unsafe.Sizeof(rawDevice{})
	if r, _, _ := rawList.Call(0, uintptr(unsafe.Pointer(&count)), size); r != 0 || count == 0 || count > 65536 {
		return nil
	}
	devices := make([]rawDevice, count)
	n, _, _ := rawList.Call(uintptr(unsafe.Pointer(&devices[0])), uintptr(unsafe.Pointer(&count)), size)
	if n > uintptr(len(devices)) {
		return nil
	}
	found := map[string]string{}
	for _, device := range devices[:n] {
		if device.kind != rawKeyboardType || device.handle == 0 {
			continue
		}
		id := instanceIdentity(rawDeviceName(device.handle))
		if id == "" {
			continue
		}
		if _, exists := found[id]; exists {
			found[id] = ""
			continue
		}
		found[id] = fmt.Sprintf("raw:%x:%s", device.handle, id)
	}
	return found
}

func observable(path string) bool { return strings.HasPrefix(path, "raw:") }
func resolveRaw(path string) (uintptr, error) {
	var h uintptr
	if _, err := fmt.Sscanf(path, "raw:%x:", &h); err == nil && h != 0 {
		id := instanceIdentity(rawDeviceName(h))
		if id != "" && path == fmt.Sprintf("raw:%x:%s", h, id) {
			return h, nil
		}
	}
	return 0, errors.New("keyboard interface no longer present")
}

// HIDP_CAPS and HIDP_BUTTON_CAPS layouts from hidpi.h. Ask the descriptor
// for keyboard usages rather than inferring a layout from the device name.
type hidCapabilities struct {
	usage, page         uint16
	lengths             [3]uint16
	reserved            [17]uint16
	nodes, inputButtons uint16
	remaining           [8]uint16
}
type buttonCapability struct {
	page                                            uint16
	report, alias                                   uint8
	bitField, link, linkUsage, linkPage             uint16
	isRange, stringRange, designatorRange, absolute uint8
	reserved                                        [10]uint32
	first, last                                     uint16
	remaining                                       [6]uint16
}

func keyboardUsageSet(path string) ([256]bool, error) {
	var usages [256]bool
	h, err := resolveRaw(path)
	if err != nil {
		return usages, err
	}
	var n uint32
	if r, _, _ := rawInfo.Call(h, ridiDescriptor, 0, uintptr(unsafe.Pointer(&n))); r != 0 || n == 0 || n > 1<<20 {
		return usages, errors.New("missing HID descriptor")
	}
	data := make([]byte, n)
	if r, _, _ := rawInfo.Call(h, ridiDescriptor, uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&n))); r != uintptr(len(data)) {
		return usages, errors.New("could not read HID descriptor")
	}
	const success = 0x110000
	var caps hidCapabilities
	if r, _, _ := hidCaps.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&caps))); r != success || caps.inputButtons == 0 {
		return usages, errors.New("keyboard has no HID input buttons")
	}
	count := caps.inputButtons
	buttons := make([]buttonCapability, count)
	if r, _, _ := hidButtons.Call(0, uintptr(unsafe.Pointer(&buttons[0])), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&data[0]))); r != success || int(count) > len(buttons) {
		return usages, errors.New("cannot inspect keyboard buttons")
	}
	for _, button := range buttons[:count] {
		if button.page != 7 {
			continue
		}
		last := button.first
		if button.isRange != 0 {
			last = button.last
		}
		for usage := button.first; usage <= last && usage < 256; usage++ {
			usages[usage] = true
		}
	}
	return usages, nil
}

func waitForDesktopKey(ctx context.Context, path string, key KeyCode) error {
	// Registration is process-wide; own it only for this bounded request.
	rawProbe.Lock()
	defer rawProbe.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	h, err := resolveRaw(path)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	window, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, 0, 0)
	if window == 0 {
		return err
	}
	defer destroyWindow.Call(window)
	// RIDEV_INPUTSINK | RIDEV_DEVNOTIFY. Legacy delivery is never blocked.
	reg := rawRegistration{1, 6, 0x100 | 0x2000, window}
	if r, _, err := registerInput.Call(uintptr(unsafe.Pointer(&reg)), 1, unsafe.Sizeof(reg)); r == 0 {
		return err
	}
	defer func() {
		reg.flags, reg.window = 1, 0 // RIDEV_REMOVE
		registerInput.Call(uintptr(unsafe.Pointer(&reg)), 1, unsafe.Sizeof(reg))
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		for i := 0; i < 64; i++ {
			var msg inputMessage
			if r, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), window, 0xfe, 0xff, 1); r == 0 {
				break
			}
			if msg.id == 0xfe {
				if msg.wparam == 2 && msg.lparam == h {
					return errors.New("keyboard disconnected")
				}
				continue
			}
			var event rawKeyboard
			n := uint32(unsafe.Sizeof(event))
			r, _, _ := readInput.Call(msg.lparam, 0x10000003, uintptr(unsafe.Pointer(&event)), uintptr(unsafe.Pointer(&n)), unsafe.Sizeof(event.header))
			defaultWindowProc.Call(window, uintptr(msg.id), msg.wparam, msg.lparam)
			if r != unsafe.Sizeof(event) || event.header.device != h || event.header.kind != rawKeyboardType || event.flags&1 != 0 || event.vkey == 255 {
				continue
			}
			prefix := byte(0)
			if event.flags&2 != 0 {
				prefix = 0xe0
			} else if event.flags&4 != 0 {
				prefix = 0xe1
			}
			code, known := ScanCodeKey(event.makeCode, prefix)
			if key == 0 || (known && code == key) {
				return ctx.Err()
			}
		}
	}
}
