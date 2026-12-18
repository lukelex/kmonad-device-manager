package platform

import (
	"context"
	"os/exec"
	"path/filepath"
	"time"
)

func (defaultSystem) Features() Features {
	return Features{Description: "macOS IORegistry", Discovery: true, SharedSupervision: true, Identification: hidObservation, InputScan: hidObservation, Validation: true, Rendering: true, Adoption: true}
}

func (s defaultSystem) ListKeyboards() ([]KeyboardDevice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Ask for the selected nodes only, without the child service trees.
	data, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-a", "-r", "-c", "IOHIDDevice", "-d", "1").Output()
	if err != nil {
		return nil, err
	}
	devices, err := registryBindings(data, s.KMonadForms())
	if err != nil {
		return nil, err
	}
	if s.KMonadForms().SerialInput != "" {
		state, err := s.StateDir()
		if err != nil {
			return nil, err
		}
		dir := filepath.Join(state, "ambiguous-serials")
		if err := s.EnsurePrivateDirectory(dir); err != nil {
			return nil, err
		}
		if err := quarantineBindings(dir, devices); err != nil {
			return nil, err
		}
	}
	for i := range devices {
		node := devices[i].Identity
		if devices[i].FallbackIdentity != "" {
			node = devices[i].FallbackIdentity
		}
		if observable(node) && !devices[i].Virtual {
			devices[i].NodePath = node
			devices[i].Availability = DeviceConnected
		}
	}
	return devices, err
}
