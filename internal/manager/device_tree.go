package manager

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type interfaceKeyboard struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type keyboardInterface struct {
	USB       *platform.USBInterface `json:"usb,omitempty"`
	Keyboards []interfaceKeyboard    `json:"keyboards"`
}

type keyboardParent struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Interfaces []keyboardInterface `json:"interfaces"`
}

func keyboardTree(devices []discoveredKeyboard, lookup func(platform.KeyboardDevice) platform.USBKeyboardParent) []keyboardParent {
	parents := []keyboardParent{}
	index := map[string]int{}
	for _, entry := range devices {
		keyboard := interfaceKeyboard{ID: entry.device.ID, Name: entry.device.DisplayName}
		parent := lookup(entry.source)
		if parent.Identity == "" {
			// Without positive USB ancestry, keep each input independent.
			parents = append(parents, keyboardParent{ID: keyboard.ID, Name: keyboard.Name, Interfaces: []keyboardInterface{{Keyboards: []interfaceKeyboard{keyboard}}}})
			continue
		}
		i, exists := index[parent.Identity]
		if !exists {
			i = len(parents)
			index[parent.Identity] = i
			name := parent.Name
			if name == "" {
				name = keyboard.Name
			}
			group := keyboardParent{ID: opaqueDeviceID("parent:" + parent.Identity), Name: name}
			for _, usb := range parent.Interfaces {
				group.Interfaces = append(group.Interfaces, keyboardInterface{USB: &usb, Keyboards: []interfaceKeyboard{}})
			}
			parents = append(parents, group)
		}
		group := &parents[i]
		matched := false
		for j := range group.Interfaces {
			child := &group.Interfaces[j]
			if child.USB.Number == parent.InterfaceNumber {
				child.Keyboards = append(child.Keyboards, keyboard)
				matched = true
				break
			}
		}
		if !matched {
			// The interface directory may disappear during discovery.
			group.Interfaces = append(group.Interfaces, keyboardInterface{USB: &platform.USBInterface{Number: parent.InterfaceNumber}, Keyboards: []interfaceKeyboard{keyboard}})
		}
	}
	return parents
}

func writeDeviceTree(w io.Writer, parents []keyboardParent, jsonOutput bool) error {
	if jsonOutput {
		return json.NewEncoder(w).Encode(map[string]any{"parents": parents})
	}
	for _, parent := range parents {
		if _, err := fmt.Fprintf(w, "%s (%s)\n", parent.Name, parent.ID); err != nil {
			return err
		}
		for _, child := range parent.Interfaces {
			if child.USB != nil {
				if _, err := fmt.Fprintf(w, "  interface %s (class %s, subclass %s, protocol %s)\n", child.USB.Number, child.USB.Class, child.USB.Subclass, child.USB.Protocol); err != nil {
					return err
				}
			}
			for _, keyboard := range child.Keyboards {
				if _, err := fmt.Fprintf(w, "    %s  %s\n", keyboard.ID, keyboard.Name); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func showDeviceTree(jsonOutput bool) int {
	devices, err := discoverKeyboardDevices()
	if err != nil {
		writeCLIError(os.Stderr, jsonOutput, "discovery_failed", err.Error())
		return 1
	}
	if err := writeDeviceTree(os.Stdout, keyboardTree(devices, host.KeyboardParent), jsonOutput); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "output_failed", err.Error())
		return 1
	}
	return 0
}
