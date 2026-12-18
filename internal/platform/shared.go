package platform

import (
	"fmt"
	"strconv"
	"strings"
)

// Shared scopes are explicit model targets, never aliases for a discovery ID.
// In particular, losing a product selection cannot turn it into a global grab.
func (f KMonadForms) SharedTarget(id string) (string, error) {
	if f.SharedInput != "" {
		if id == "scope:all" {
			return f.SharedInput, nil
		}
		if product, ok := strings.CutPrefix(id, "scope:product:"); ok && f.SharedName && strings.TrimSpace(product) != "" && !strings.ContainsAny(product, "\x00\r\n") {
			return f.SharedInput + ":" + product, nil
		}
	}
	return "", fmt.Errorf("invalid shared input scope")
}

func (f KMonadForms) ScopeID(target string) string {
	if f.SharedInput == "" {
		return ""
	}
	if target == f.SharedInput {
		return "scope:all"
	}
	if name, ok := strings.CutPrefix(target, f.SharedInput+":"); ok && f.SharedName && name != "" {
		return "scope:product:" + name
	}
	return ""
}

func (f KMonadForms) SharedDefcfg(id string) (string, error) {
	target, err := f.SharedTarget(id)
	if err != nil {
		return "", err
	}
	input := f.SharedInput
	if _, name, named := strings.Cut(target, ":"); named {
		input += " " + strconv.Quote(name)
	}
	return "(defcfg\n  input (" + input + ")\n  output (" + f.Output + ")\n)", nil
}
