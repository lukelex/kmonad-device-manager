package platform

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Use only the tuple the fork matches. Registry IDs can be reused after a
// reboot and are reserved for live observation, never saved configurations.
func (f KMonadForms) SerialBinding(vendor, product, serial string) (target, input string, err error) {
	vid, e1 := strconv.ParseUint(vendor, 10, 16)
	pid, e2 := strconv.ParseUint(product, 10, 16)
	if f.SerialInput == "" || e1 != nil || e2 != nil || vid == 0 || pid == 0 || strings.TrimSpace(serial) == "" ||
		len(serial) >= 1024 || !utf8.ValidString(serial) || strings.IndexFunc(serial, unicode.IsControl) >= 0 {
		return "", "", fmt.Errorf("invalid keyboard serial selector")
	}
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(serial)
	input = fmt.Sprintf(`%s %d %d "%s"`, f.SerialInput, vid, pid, quoted)
	return fmt.Sprintf("binding:%x", sha256.Sum256([]byte(input))), input, nil
}

func (f KMonadForms) IsBinding(target string) bool {
	return f.SerialInput != "" && strings.HasPrefix(target, "binding:") && len(target) == len("binding:")+64
}

func (f KMonadForms) BindingDefcfg(device KeyboardDevice) (string, error) {
	if !f.IsBinding(device.Identity) || device.Virtual || device.CaptureInput == "" ||
		fmt.Sprintf("binding:%x", sha256.Sum256([]byte(device.CaptureInput))) != device.Identity {
		return "", fmt.Errorf("keyboard has no unique serial binding")
	}
	return "(defcfg\n  input (" + device.CaptureInput + ")\n  output (" + f.Output + ")\n)", nil
}

func (d *KeyboardDevice) dropBinding() {
	d.Identity, d.FallbackIdentity = d.FallbackIdentity, ""
	d.IdentityStability, d.CaptureInput = "", ""
}

// If two services ever present the same tuple, either could be the sole
// survivor on the next scan. Keep a create-only marker across restarts;
// concurrent discovery clients must never overwrite each other's evidence.
func quarantineBindings(dir string, devices []KeyboardDevice) error {
	for i := range devices {
		d := &devices[i]
		if d.CaptureInput == "" && d.ambiguousBinding == "" {
			continue
		}
		target := d.Identity
		if d.ambiguousBinding != "" {
			target = d.ambiguousBinding
		}
		path := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(target))))
		if d.ambiguousBinding != "" {
			if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
				return err
			}
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			d.dropBinding()
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
