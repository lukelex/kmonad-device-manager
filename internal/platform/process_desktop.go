//go:build darwin || windows

package platform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type desktopChild struct {
	cmd       *exec.Cmd
	args      []string
	start     uint64
	release   func()
	ready     *atomic.Bool
	checkExec func(int) bool
}

// Keep the exact argument vector we launched. Never infer ownership from a
// display name or a substring of the command line.
var desktopChildren sync.Map

func (child *desktopChild) PID() int { return child.cmd.Process.Pid }
func (child *desktopChild) Wait() error {
	defer desktopChildren.CompareAndDelete(child.PID(), child)
	defer child.release()
	return child.cmd.Wait()
}

func (defaultSystem) KMonadAvailable(command string) bool {
	_, err := exec.LookPath(command)
	return err == nil && verifyEngine(command) == nil
}

func (s defaultSystem) KMonadVersion(ctx context.Context, command string) (string, error) {
	return s.probeEngine(ctx, command, "--version")
}
func (s defaultSystem) KMonadHelp(ctx context.Context, command string) (string, error) {
	return s.probeEngine(ctx, command, "--help")
}
func (s defaultSystem) probeEngine(ctx context.Context, command, flag string) (string, error) {
	var output bytes.Buffer
	child, err := s.StartKMonad(command, []string{flag}, &output, &output)
	if err != nil {
		return "", err
	}
	info := s.StartedProcess(child.PID())
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case err := <-done:
		return strings.TrimSpace(output.String()), err
	case <-ctx.Done():
		_ = s.SignalChild(child.PID(), info, SignalKill)
		<-done
		return "", ctx.Err()
	}
}

func (s defaultSystem) StartKMonad(command string, args []string, stdout, stderr io.Writer) (ChildProcess, error) {
	return s.StartControlled(command, args, nil, stdout, stderr)
}
func (s defaultSystem) StartControlled(command string, args []string, stdin *os.File, stdout, stderr io.Writer) (ChildProcess, error) {
	if err := verifyEngine(command); err != nil {
		return nil, err
	}
	cmd := exec.Command(command, args...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	s.ConfigureChild(cmd)
	child := &desktopChild{cmd: cmd, args: cmd.Args}
	release, err := child.startCommand()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, ErrCommandNotFound
		}
		return nil, err
	}
	child.start, child.release = s.ProcessStartTime(cmd.Process.Pid), release
	desktopChildren.Store(child.PID(), child)
	return child, nil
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

func (s defaultSystem) ProcessMatchesCommand(pid int, command, config string) bool {
	if raw, ok := desktopChildren.Load(pid); ok {
		child := raw.(*desktopChild)
		args := child.args
		return child.start != 0 && child.start == s.ProcessStartTime(pid) && mappingArgs(args, command, config)
	}
	return recoveredCommandMatches(pid, command, config)
}

func (s defaultSystem) PIDExists(pid int) bool { return pid > 0 && s.ProcessStartTime(pid) != 0 }
func (s defaultSystem) ProcessResponsive(pid int) bool {
	if raw, ok := desktopChildren.Load(pid); ok {
		child := raw.(*desktopChild)
		if child.ready != nil && !child.ready.Load() {
			return false
		}
		if child.checkExec != nil && !child.checkExec(pid) {
			return false
		}
	}
	return s.PIDExists(pid)
}
func (s defaultSystem) ManagerProcessExists(pid int) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	actual, err := os.Stat(s.ProcessCommandLine(pid))
	if err != nil {
		return false
	}
	expected, err := os.Stat(self)
	return err == nil && os.SameFile(actual, expected)
}

func (s defaultSystem) WorldWritable(path string) (bool, error) {
	signature, err := s.FileSignature(path)
	return signature.WorldWritable(), err
}
