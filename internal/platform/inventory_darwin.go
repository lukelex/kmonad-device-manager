package platform

import (
	"context"
	"os/exec"
	"time"
)

func (defaultSystem) Features() Features {
	return Features{Description: "macOS IORegistry", Discovery: true, SharedSupervision: true}
}

func (defaultSystem) ListKeyboards() ([]KeyboardDevice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Ask for the selected nodes only, without the child service trees.
	data, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-a", "-r", "-c", "IOHIDDevice", "-d", "1").Output()
	if err != nil {
		return nil, err
	}
	return registryKeyboards(data)
}
