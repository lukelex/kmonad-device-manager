//go:build darwin || windows

package platform

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPortableNativeChild(t *testing.T) {
	const arg = "-test.run=^TestPortableNativeChild$"
	if marker := os.Getenv("KDM_CHILD_MARKER"); marker != "" {
		if err := os.WriteFile(marker, []byte("ready"), 0o600); err != nil {
			os.Exit(1)
		}
		time.Sleep(20 * time.Second)
		os.Exit(2)
	}
	marker := filepath.Join(t.TempDir(), "ready")
	t.Setenv("KDM_CHILD_MARKER", marker)
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	system := Default()
	if !system.ManagerProcessExists(os.Getpid()) {
		t.Fatal("status cannot verify the running manager executable")
	}
	child, err := system.StartKMonad(command, []string{arg}, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	pid := child.PID()
	info := system.StartedProcess(pid)
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	defer func() { _ = system.SignalChild(pid, info, SignalKill) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if info.StartTick == 0 || !system.ProcessMatchesCommand(pid, command, arg) || system.ProcessMatchesCommand(pid, command, "other") {
		t.Fatal("child identity mismatch")
	}
	stale := info
	stale.StartTick++
	if err := system.SignalChild(pid, stale, SignalKill); !errors.Is(err, ErrProcessGone) {
		t.Fatalf("stale signal: %v", err)
	}
	if err := system.SignalChild(pid, info, SignalKill); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not stop")
	}
	if system.PIDExists(pid) {
		t.Fatal("child is still alive")
	}
}

func TestPortableControlledMappingArgs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	if !mappingArgs([]string{"engine", "--status-json", "--control", "--state-file", path, "layout"}, "engine", "layout") {
		t.Fatal("valid controlled launch rejected")
	}
	for _, a := range [][]string{{"engine", "--dry-run", "layout"}, {"engine", "--control", "--state-file", "relative", "layout"}, {"engine", "--control", "other"}} {
		if mappingArgs(a, "engine", "layout") {
			t.Fatal(a)
		}
	}
}
