//go:build linux || darwin

package platform

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type unixLock struct{ file *os.File }

func (defaultSystem) EnsurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return fmt.Errorf("%s must be a private directory with mode 0700 owned by the manager user", path)
	}
	return nil
}

type unixAPIListener struct {
	listener *net.UnixListener
	path     string
}

type unixAPIConnection struct{ *net.UnixConn }

func (lock *unixLock) Close() error {
	if lock == nil || lock.file == nil {
		return nil
	}
	_ = syscall.Flock(int(lock.file.Fd()), syscall.LOCK_UN)
	err := lock.file.Close()
	lock.file = nil
	return err
}

func (system defaultSystem) AcquireLock() (Lock, string, error) {
	base, err := system.RuntimeDir()
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, "", err
	}
	path := filepath.Join(base, "kmonad-device-manager.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, "", err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, "", ErrLockHeld
		}
		return nil, "", err
	}
	return &unixLock{file: file}, path, nil
}

func (defaultSystem) DialAPISocket(path string) (APIConnection, error) {
	socket, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		return nil, err
	}
	connection := socket.(*net.UnixConn)
	uid, err := peerUIDFor(connection)
	if err != nil || uid != os.Geteuid() {
		_ = connection.Close()
		return nil, fmt.Errorf("cannot authenticate API server as manager user")
	}
	return &unixAPIConnection{UnixConn: connection}, nil
}

func (defaultSystem) ListenAPISocket(path string) (APIListener, error) {
	directory := filepath.Dir(path)
	info, err := os.Stat(directory)
	if err != nil {
		return nil, fmt.Errorf("inspect API directory: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return nil, fmt.Errorf("API directory is not owned by the manager user")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("API directory permissions must not grant group or other access")
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to replace non-socket API path")
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) {
			return nil, fmt.Errorf("refusing to replace API socket not owned by the manager user")
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale API socket: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect API socket path: %w", err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		_ = os.Remove(path)
		return nil, fmt.Errorf("set API socket permissions: %w", err)
	}
	return &unixAPIListener{listener: listener, path: path}, nil
}

func (listener *unixAPIListener) Accept() (APIConnection, error) {
	for {
		connection, err := listener.listener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		peerUID, err := peerUIDFor(connection)
		if err != nil || peerUID != os.Geteuid() {
			_ = connection.Close()
			continue
		}
		return unixAPIConnection{UnixConn: connection}, nil
	}
}

func (listener *unixAPIListener) Close() error {
	if listener == nil || listener.listener == nil {
		return nil
	}
	err := listener.listener.Close()
	if removeErr := os.Remove(listener.path); removeErr != nil && !os.IsNotExist(removeErr) && err == nil {
		err = removeErr
	}
	return err
}

func peerUIDFor(connection *net.UnixConn) (int, error) {
	raw, err := connection.SyscallConn()
	if err != nil {
		return 0, err
	}
	var peerUID int
	var controlErr error
	err = raw.Control(func(fd uintptr) {
		credentials, err := socketCredentials(int(fd))
		if err != nil {
			controlErr = err
			return
		}
		peerUID = int(credentials.Uid)
	})
	if err != nil {
		return 0, err
	}
	if controlErr != nil {
		return 0, controlErr
	}
	return peerUID, nil
}
