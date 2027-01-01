package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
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

func (defaultSystem) KMonadHelp(ctx context.Context, command string) (string, error) {
	if err := verifyEngine(command); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, command, "--help")
	cmd.WaitDelay = 100 * time.Millisecond
	data, err := cmd.Output()
	return string(data), err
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
