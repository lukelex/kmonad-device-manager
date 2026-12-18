//go:build darwin || linux

package platform

import (
	"os"
	"os/exec"
	"syscall"
)

// Darwin has no Pdeathsig. Install the guard *before* exec, in a new
// process group, so even a controller killed inside Start cannot orphan a
// grab. Only the controller owns the write end. The guard signals its own
// group on EOF, never a numeric PID read from disk. No command or snapshot
// text is interpolated into the script. Linux also exercises this for the
// broker tests; the Linux manager still uses Pdeathsig.
func startLeasedCommand(cmd *exec.Cmd) (func(), error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	if _, err := exec.LookPath(cmd.Path); err != nil {
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	const guard = `
set -e
( trap '' HUP INT TERM; read -r unused || kill -KILL 0 ) <&3 >/dev/null 2>&1 &
test -n "$!"
exec 3<&-
exec "$@"
`
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.ExtraFiles = []*os.File{reader}
	cmd.Args = append([]string{"/bin/sh", "-c", guard, "kdm-lease", cmd.Path}, cmd.Args[1:]...)
	cmd.Path = "/bin/sh"
	if err := cmd.Start(); err != nil {
		writer.Close()
		return nil, err
	}
	return func() { _ = writer.Close() }, nil
}
