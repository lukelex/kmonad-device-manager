package platform

import (
	"context"
	"io"
	"os/exec"
	"testing"
	"time"
)

func TestPortableDirectExecIdentity(t *testing.T) {
	system := defaultSystem{}
	child, err := system.StartKMonad("sleep", []string{"10"}, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	pid := child.PID()
	defer func() {
		_ = system.SignalChild(pid, system.StartedProcess(pid), SignalKill)
		_ = child.Wait()
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !system.ProcessResponsive(pid) {
		if time.Now().After(deadline) {
			t.Fatal("direct executable never became healthy")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The PID exists and the manager's cached ownership matches, but
	// the live executable has the wrong argument for this claim.
	other := &desktopChild{cmd: exec.Command("sleep", "11")}
	release, err := other.startCommand()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { release(); _ = other.cmd.Wait() }()
	if other.checkExec == nil || other.checkExec(pid) {
		t.Fatal("accepted an unrelated live process")
	}
}

func TestPortableBrokerExecIdentity(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "10")
	release, err := startLeasedCommand(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { release(); _ = cmd.Wait() }()
	if err := confirmBrokerExec(context.Background(), cmd.Process.Pid, "/bin/sleep", "10"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := confirmBrokerExec(ctx, cmd.Process.Pid, "/bin/sleep", "11"); err == nil {
		t.Fatal("acknowledged a different argument")
	}
}
