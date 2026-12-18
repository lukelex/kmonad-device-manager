//go:build darwin || windows

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type desktopChild struct {
	cmd     *exec.Cmd
	start   uint64
	release func()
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
	return err == nil
}

func (s defaultSystem) KMonadVersion(ctx context.Context, command string) (string, error) {
	var output bytes.Buffer
	child, err := s.StartKMonad(command, []string{"--version"}, &output, &output)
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
	cmd := exec.Command(command, args...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	s.ConfigureChild(cmd)
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, ErrCommandNotFound
		}
		return nil, err
	}
	release, err := containChild(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("contain KMonad child: %w", err)
	}
	child := &desktopChild{cmd: cmd, start: s.ProcessStartTime(cmd.Process.Pid), release: release}
	desktopChildren.Store(child.PID(), child)
	return child, nil
}

func (s defaultSystem) ProcessMatchesCommand(pid int, command, config string) bool {
	if raw, ok := desktopChildren.Load(pid); ok {
		child := raw.(*desktopChild)
		args := child.cmd.Args
		return child.start != 0 && child.start == s.ProcessStartTime(pid) && len(args) == 2 && args[0] == command && args[1] == config
	}
	return recoveredCommandMatches(pid, command, config)
}

func (s defaultSystem) PIDExists(pid int) bool         { return pid > 0 && s.ProcessStartTime(pid) != 0 }
func (s defaultSystem) ProcessResponsive(pid int) bool { return s.PIDExists(pid) }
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
