//go:build darwin && cgo

package platform

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation -framework CoreGraphics
#include <CoreGraphics/CoreGraphics.h>
#include <IOKit/IOKitLib.h>
#include <IOKit/hid/IOHIDManager.h>
#include <stdlib.h>

// Follow only the IOService parent chain. A product or location property
// alone cannot establish that two collections belong to the same device.
static uint64_t usb_parent(uint64_t identity, int *number) {
	CFMutableDictionaryRef match = IORegistryEntryIDMatching(identity);
	if (!match) return 0;
	io_registry_entry_t node = IOServiceGetMatchingService(0, match);
	uint64_t parent = 0;
	while (node) {
		if (IOObjectConformsTo(node,"IOUSBHostInterface")) {
			CFTypeRef value = IORegistryEntryCreateCFProperty(node, CFSTR("bInterfaceNumber"), NULL, 0);
			if (value) {
				if (CFGetTypeID(value)==CFNumberGetTypeID())
					CFNumberGetValue((CFNumberRef)value,kCFNumberIntType,number);
				CFRelease(value);
			}
		}
		if (IOObjectConformsTo(node,"IOUSBHostDevice")) {
			IORegistryEntryGetRegistryEntryID(node,&parent);
			IOObjectRelease(node);
			break;
		}
		io_registry_entry_t next = 0;
		IOReturn status = IORegistryEntryGetParentEntry(node,kIOServicePlane,&next);
		IOObjectRelease(node);
		if (status != kIOReturnSuccess) break;
		node = next;
	}
	return parent;
}

static IOHIDDeviceRef keyboard(uint64_t identity) {
	CFMutableDictionaryRef match = IORegistryEntryIDMatching(identity);
	if (!match) return NULL;
	io_service_t service = IOServiceGetMatchingService(0, match);
	if (!service) return NULL;
	IOHIDDeviceRef device = IOHIDDeviceCreate(NULL, service);
	IOObjectRelease(service);
	return device;
}

static int keyboard_usages(uint64_t identity, unsigned char *usages) {
	IOHIDDeviceRef device = keyboard(identity);
	if (!device) return 0;
	CFArrayRef elements = IOHIDDeviceCopyMatchingElements(device, NULL, 0);
	CFRelease(device);
	if (!elements) return 0;
	for (CFIndex i=0; i<CFArrayGetCount(elements); ++i) {
		IOHIDElementRef e = (IOHIDElementRef)CFArrayGetValueAtIndex(elements,i);
		uint32_t usage = IOHIDElementGetUsage(e);
		if (IOHIDElementGetUsagePage(e)==7 && usage<256 &&
		    IOHIDElementGetType(e)<=kIOHIDElementTypeInput_ScanCodes) usages[usage]=1;
	}
	CFRelease(elements);
	return 1;
}

typedef struct { IOHIDDeviceRef device; unsigned char accepted[256]; int result; } probe;

static void receive_press(void *context, IOReturn result, void *sender, IOHIDValueRef value) {
	probe *p = context;
	if (result != kIOReturnSuccess || !value) { p->result=-1; return; }
	IOHIDElementRef e = IOHIDValueGetElement(value);
	uint32_t usage = IOHIDElementGetUsage(e);
	if (IOHIDElementGetUsagePage(e)==7 && usage<256 && p->accepted[usage] &&
	    IOHIDValueGetIntegerValue(value)==1) p->result=1;
}

static void removed(void *context, IOReturn result, void *sender) {
	((probe*)context)->result=-1;
}

static probe *begin_probe(uint64_t identity, unsigned char *accepted) {
	IOHIDDeviceRef device=keyboard(identity);
	if (!device) return NULL;
	if (IOHIDDeviceOpen(device,0)!=kIOReturnSuccess) {CFRelease(device);return NULL;}
	probe *p=calloc(1,sizeof(probe));
	if (!p) {IOHIDDeviceClose(device,0); CFRelease(device);return NULL;}
	p->device=device;
	for (int i=0;i<256;i++) p->accepted[i]=accepted[i];
	IOHIDDeviceRegisterInputValueCallback(device,receive_press,p);
	IOHIDDeviceRegisterRemovalCallback(device,removed,p);
	IOHIDDeviceScheduleWithRunLoop(device,CFRunLoopGetCurrent(),kCFRunLoopDefaultMode);
	return p;
}

static int step_probe(probe *p) {
	CFRunLoopRunInMode(kCFRunLoopDefaultMode,0.025,true);
	return p->result;
}

static void end_probe(probe *p) {
	IOHIDDeviceUnscheduleFromRunLoop(p->device,CFRunLoopGetCurrent(),kCFRunLoopDefaultMode);
	IOHIDDeviceClose(p->device,0);
	CFRelease(p->device);
	free(p);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

const hidObservation = true

func inputMonitoring() bool { return bool(C.CGPreflightListenEventAccess()) }

func (defaultSystem) KeyboardParent(device KeyboardDevice) USBKeyboardParent {
	number := C.int(-1)
	if id := C.usb_parent(entryID(device.Identity), &number); id != 0 && number >= 0 && number <= 255 {
		return USBKeyboardParent{Identity: fmt.Sprintf("usb:%d", id), InterfaceNumber: fmt.Sprintf("%02x", number)}
	}
	return USBKeyboardParent{}
}

func entryID(path string) C.uint64_t {
	raw, ok := strings.CutPrefix(path, "ioreg:")
	if !ok {
		return 0
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return C.uint64_t(id)
}
func observable(path string) bool { return entryID(path) != 0 }

func keyboardUsageSet(path string) ([256]bool, error) {
	var result [256]bool
	var usages [256]C.uchar
	if C.keyboard_usages(entryID(path), &usages[0]) == 0 {
		return result, errors.New("HID elements unavailable")
	}
	for i, v := range usages {
		result[i] = v != 0
	}
	return result, nil
}

func waitForDesktopKey(ctx context.Context, path string, key KeyCode) error {
	var accepted [256]C.uchar
	for i := 4; i < len(accepted); i++ {
		k, known := HIDKey(7, uint16(i))
		if key == 0 || (known && k == key) {
			accepted[i] = 1
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	p := C.begin_probe(entryID(path), &accepted[0])
	if p == nil {
		return errors.New("cannot open HID device; check Input Monitoring")
	}
	defer C.end_probe(p)
	for ctx.Err() == nil {
		switch C.step_probe(p) {
		case 1:
			return nil
		case -1:
			return errors.New("HID device removed")
		}
	}
	return ctx.Err()
}
