package platform

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func (defaultSystem) ConfigureChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func (child *desktopChild) configureBrokerReadiness() {
	const adapter = launchRoot + "/kdm-launch"
	if child.cmd.Path != adapter {
		expected, err := os.Stat(adapter)
		if err != nil {
			return
		}
		actual, err := os.Stat(child.cmd.Path)
		if err != nil || !os.SameFile(expected, actual) {
			return
		}
	}
	// Only the installed adapter reserves stdout for the launch protocol.
	ack := &brokerAcknowledgement{}
	child.cmd.Stdout, child.ready = ack, &ack.ready
}

func (child *desktopChild) startCommand() (func(), error) {
	cmd := child.cmd
	if len(cmd.Args) == 2 && cmd.Args[1] != "--version" {
		child.configureBrokerReadiness()
		// The guard starts as /bin/sh and keeps the PID across exec.
		// Use the resolved executable passed to the shell, not an alias
		// supplied via PATH, and keep ownership checks usable during startup.
		path, snapshot := cmd.Path, cmd.Args[1]
		child.checkExec = func(pid int) bool {
			return recoveredCommandMatches(pid, path, snapshot)
		}
		return startLeasedCommand(cmd)
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	return func() { _ = (defaultSystem{}).CleanupDescendants(pid, ProcessInfo{GroupID: pid}) }, nil
}

func (defaultSystem) TerminationSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

func (defaultSystem) ProcessStartTime(pid int) uint64 {
	if pid <= 0 {
		return 0
	}
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || k == nil || k.Proc.P_pid != int32(pid) || k.Proc.P_stat == 5 {
		return 0
	}
	return uint64(k.Proc.P_starttime.Nano())
}

// KERN_PROCARGS2: argc, executable path, padding, argv, environment.
// Only return the executable and the two expected mapping arguments.
func darwinCommand(pid int) (string, []string) {
	if pid <= 0 {
		return "", nil
	}
	data, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(data) < 5 {
		return "", nil
	}
	path, rest, ok := bytes.Cut(data[4:], []byte{0})
	if !ok {
		return "", nil
	}
	if binary.NativeEndian.Uint32(data) != 2 {
		return string(path), nil
	}
	args := bytes.SplitN(bytes.TrimLeft(rest, "\x00"), []byte{0}, 3)
	if len(args) != 3 {
		return string(path), nil
	}
	return string(path), []string{string(args[0]), string(args[1])}
}

func (defaultSystem) ProcessCommandLine(pid int) string {
	path, _ := darwinCommand(pid)
	return path
}

func recoveredCommandMatches(pid int, command, config string) bool {
	path, args := darwinCommand(pid)
	if len(args) != 2 || args[0] != command || args[1] != config {
		return false
	}
	resolved, err := exec.LookPath(command)
	if err != nil {
		return false
	}
	expected, err := os.Stat(resolved)
	if err != nil {
		return false
	}
	actual, err := os.Stat(path)
	return err == nil && os.SameFile(expected, actual)
}

func (s defaultSystem) StartedProcess(pid int) ProcessInfo {
	info := ProcessInfo{StartTick: s.ProcessStartTime(pid), GroupID: pid}
	if raw, ok := desktopChildren.Load(pid); ok && raw.(*desktopChild).ready != nil {
		info.ActivationTimeout = brokerActivationTimeout
	}
	return info
}
func (s defaultSystem) SignalChild(pid int, info ProcessInfo, signal Signal) error {
	if pid <= 0 || info.StartTick == 0 || info.StartTick != s.ProcessStartTime(pid) {
		return ErrProcessGone
	}
	group, err := unix.Getpgid(pid)
	if err != nil || group != pid || info.GroupID != pid {
		return ErrProcessGone
	}
	sig := unix.SIGTERM
	if signal == SignalKill {
		sig = unix.SIGKILL
	} else if signal == SignalInterrupt {
		sig = unix.SIGINT
	}
	return unix.Kill(-pid, sig)
}
func (s defaultSystem) CleanupDescendants(pid int, info ProcessInfo) error {
	if pid <= 0 || info.GroupID != pid || s.PIDExists(pid) {
		return ErrProcessGone
	}
	return unix.Kill(-pid, unix.SIGKILL)
}

func (defaultSystem) FileSignature(path string) (FileSignature, error) {
	info, err := os.Stat(path)
	if err != nil {
		return FileSignature{}, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	return FileSignature{Device: uint64(stat.Dev), Inode: stat.Ino, Modified: info.ModTime().UnixNano(), Size: info.Size(), mode: uint32(stat.Mode)}, nil
}
