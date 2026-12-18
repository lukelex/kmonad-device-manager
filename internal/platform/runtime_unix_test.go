//go:build linux || darwin

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPortableAPISocketSecuresSocketAndRemovesItOnClose(t *testing.T) {
	// Keep the path within the Darwin sockaddr_un limit even on CI.
	directory, err := os.MkdirTemp("/tmp", "kdm-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "api.sock")
	listener, err := (defaultSystem{}).ListenAPISocket(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected API socket mode: %v", info.Mode())
	}
	accepted := make(chan APIConnection, 1)
	acceptErr := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- connection
	}()
	connection, err := Default().DialAPISocket(path)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	select {
	case peer := <-accepted:
		_ = peer.Close()
	case err := <-acceptErr:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("same-user API connection was not accepted")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("API socket was not removed: %v", err)
	}
}

func TestPortableAPISocketRefusesUnsafeExistingPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.sock")
	if err := os.WriteFile(path, []byte("do not replace"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (defaultSystem{}).ListenAPISocket(path); err == nil {
		t.Fatal("non-socket API path was replaced")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "do not replace" {
		t.Fatalf("unsafe API path was changed: %q, %v", data, err)
	}
}
