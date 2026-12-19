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
func TestResourceCatalog(t *testing.T) {
	for _, a := range resourceAliases {
		found := false
		for _, c := range commandHelp {
			if c.Name == a.name && len(c.Examples) > 0 {
				found = true
			}
		}
		if !found {
			t.Errorf("missing examples for %s", a.name)
		}
	}
}
func TestCatalogInputLimit(t *testing.T) {
	for _, data := range []string{"abcd", "abcde"} {
		got, err := readCandidateStream(strings.NewReader(data), 4)
		if (err == nil) != (len(data) == 4) || err == nil && string(got) != data {
			t.Fatalf("%q %v", got, err)
		}
	}
}
