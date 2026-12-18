package platform

import (
	"context"
	"os/exec"
	"time"
)

func (defaultSystem) Features() Features {
	return Features{Description: "macOS IORegistry", Discovery: true, SharedSupervision: true, Identification: hidObservation, InputScan: hidObservation, Validation: true, Rendering: true, Adoption: true}
}

func (defaultSystem) ListKeyboards() ([]KeyboardDevice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Ask for the selected nodes only, without the child service trees.
	data, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-a", "-r", "-c", "IOHIDDevice", "-d", "1").Output()
	if err != nil {
		return nil, err
	}
	devices, err := registryKeyboards(data)
	for i := range devices {
		if observable(devices[i].Identity) && !devices[i].Virtual {
			devices[i].NodePath = devices[i].Identity
			devices[i].Availability = DeviceConnected
		}
	}
	return devices, err
}
