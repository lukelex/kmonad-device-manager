package platform

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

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
