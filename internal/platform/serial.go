package platform

import (
	"crypto/sha256"
	"fmt"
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
	if f.SerialInput == "" || e1 != nil || e2 != nil || strings.TrimSpace(serial) == "" ||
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
