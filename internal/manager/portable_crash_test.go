//go:build linux || darwin || windows

package manager

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type crashBeforeMetadata struct{ platform.System }

func (s crashBeforeMetadata) CommitFile(stage, path string) error {
	if filepath.Ext(path) == ".json" {
		os.Exit(17)
	}
	return s.System.CommitFile(stage, path)
}

// Kill a writer between the content and metadata commits. A fresh reader
// must use the old revision, then be able to reuse the abandoned number.
func TestPortableInterruptedRevision(t *testing.T) {
	const id = "cfg_0123456789abcdef0123456789abcdef"
	open := func(dir string) *manager {
		m := &manager{}
		if err := m.openManagedConfigurationStore(dir); err != nil {
			t.Fatal(err)
		}
		return m
	}
	write := func(m *manager, rev uint64, text string) {
		data := []byte(text)
		cfg := managedConfiguration{Version: managedConfigurationStoreVersion, ID: id, Name: "keyboard", Model: ManagedConfigurationModel{DeviceID: "scope:all", Behavior: text}, Revision: rev, Digest: configurationDigest(data)}
		if err := m.storeManagedConfiguration(cfg, data); err != nil {
			t.Fatal(err)
		}
	}
	if dir := os.Getenv("KDM_CRASH_STORE"); dir != "" {
		m := open(dir)
		host = crashBeforeMetadata{host}
		write(m, 2, "interrupted")
		t.Fatal("failed to interrupt metadata commit")
	}
	dir := filepath.Join(t.TempDir(), "store")
	write(open(dir), 1, "original")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestPortableInterruptedRevision$")
	cmd.Env = append(os.Environ(), "KDM_CRASH_STORE="+dir)
	var exit *exec.ExitError
	if out, err := cmd.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 17 {
		t.Fatalf("writer: %v %s", err, out)
	}
	check := func(rev uint64, text string) *manager {
		m := open(dir)
		cfg := m.managedConfigs[id]
		data, err := os.ReadFile(m.managedConfigurationPath(cfg))
		if err != nil || cfg.Revision != rev || string(data) != text || m.managedTampered[id] {
			t.Fatalf("reopened revision %d: %q, %v", cfg.Revision, data, err)
		}
		return m
	}
	write(check(1, "original"), 2, "replacement")
	check(2, "replacement")
}
