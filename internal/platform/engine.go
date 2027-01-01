package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Set by the packager. An empty digest identifies a standalone build.
var engineSHA256 string

func (defaultSystem) HasBundledEngine() bool { return engineSHA256 != "" }

// Only doctor calls this. Do not execute an unrelated installation to probe it.
func (defaultSystem) SystemKMonadAvailable() bool {
	_, err := exec.LookPath("kmonad")
	return err == nil
}

func (defaultSystem) Engine() (command, source string) {
	if override := os.Getenv("KMONAD_COMMAND"); override != "" {
		return override, "override"
	}
	if engineSHA256 == "" {
		return "kmonad", "system"
	}
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return "", "bundled"
	}
	name := "kmonad"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), "..", "lib", "kmonad-device-manager", "engines", engineSHA256, name), "bundled"
}

func verifyEngine(command string) error {
	if engineSHA256 == "" {
		return nil
	}
	path, source := (defaultSystem{}).Engine()
	if source == "override" && command == path {
		return nil
	}
	if path == "" || command != path {
		return errors.New("unexpected bundled KMonad path")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != engineSHA256 {
		return errors.New("bundled KMonad integrity check failed")
	}
	return nil
}

func mappingArgs(args []string, command, config string) bool {
	if len(args) < 2 || args[0] != command || args[len(args)-1] != config {
		return false
	}
	if len(args) == 2 {
		return true
	}
	flags := args[1 : len(args)-1]
	if flags[0] == "--status-json" {
		flags = flags[1:]
	}
	if len(flags) == 0 || flags[0] != "--control" {
		return false
	}
	return len(flags) == 1 || len(flags) == 3 && flags[1] == "--state-file" && filepath.IsAbs(flags[2])
}
