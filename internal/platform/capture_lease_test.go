//go:build darwin || linux

package platform

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

// The TCP connection is held only by the capture child. EOF demonstrates
// actual process termination even on runners that do not reap orphans.
func TestPortableControllerDeathBeforeStatus(t *testing.T) {
	const run = "-test.run=^TestPortableControllerDeathBeforeStatus$"
	switch os.Getenv("KDM_LEASE_ROLE") {
	case "capture":
		conn, err := net.Dial("tcp", os.Getenv("KDM_LEASE_ADDRESS"))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintln(conn, "capturing")
		time.Sleep(20 * time.Second)
		return
	case "controller":
		cmd := exec.Command(os.Args[0], run)
		cmd.Env = append(os.Environ(), "KDM_LEASE_ROLE=capture")
		release, err := startLeasedCommand(cmd)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		_ = cmd.Wait()
		return
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_ = listener.SetDeadline(time.Now().Add(8 * time.Second))
	controller := exec.Command(os.Args[0], run)
	controller.Env = append(os.Environ(), "KDM_LEASE_ROLE=controller", "KDM_LEASE_ADDRESS="+listener.Addr().String())
	if err := controller.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = controller.Process.Kill(); _ = controller.Wait() }()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	if line, err := reader.ReadString('\n'); err != nil || line != "capturing\n" {
		t.Fatalf("capture did not start: %q %v", line, err)
	}
	if err := controller.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Fatalf("capture survived controller death: %v", err)
	}
}
