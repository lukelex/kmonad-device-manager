package manager

import (
	"strings"
	"testing"
)

func TestFocusedHelp(t *testing.T) {
	output := captureStdout(t, func() {
		if contextualHelp([]string{"config", "update"}, true) != 0 {
			t.Error("help failed")
		}
	})
	if !strings.Contains(output, "config update CONFIGURATION_ID") || strings.Contains(output, "events subscribe") {
		t.Fatal(output)
	}
}
