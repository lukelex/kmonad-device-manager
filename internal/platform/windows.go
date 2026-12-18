//go:build windows

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Shared capture does not imply support for exact physical selectors.
type defaultSystem struct{ unsupportedSystem }

func (defaultSystem) KMonadForms() KMonadForms {
	return KMonadForms{SharedInput: "low-level-hook", Output: "send-event-sink"}
}

func (defaultSystem) Platform() string { return "windows" }

func captureChecks() []ReadinessCheck {
	var session uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil || session == 0 {
		return []ReadinessCheck{{Summary: "Windows hook requires an interactive user session"}}
	}
	return []ReadinessCheck{{Ready: true, Summary: "Running outside Windows service session zero"}}
}
func (defaultSystem) Backend() string { return "windows-hook-shared" }

func (defaultSystem) PlatformVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

func (s defaultSystem) BackendVersion() string { return s.PlatformVersion() }

func (defaultSystem) UserServiceStatus(string) (bool, bool, bool) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return false, false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", `$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value; (Get-ScheduledTask -TaskName "KMonadDeviceManager-$sid" -ErrorAction SilentlyContinue).State.ToString()`)
	output, err := cmd.Output()
	if err != nil {
		return !os.IsNotExist(err), false, false
	}
	state := strings.TrimSpace(string(output))
	return true, state == "Running" || state == "Ready" || state == "Queued", state == "Running"
}

type windowsLock struct{ handle windows.Handle }

func (lock *windowsLock) Close() error {
	if lock.handle == windows.InvalidHandle {
		return nil
	}
	err := windows.CloseHandle(lock.handle)
	lock.handle = windows.InvalidHandle
	return err
}

func (system defaultSystem) AcquireLock() (Lock, string, error) {
	base, err := system.RuntimeDir()
	if err != nil {
		return nil, "", err
	}
	path := filepath.Join(base, "kmonad-device-manager.lock")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, "", err
	}
	// No sharing: ownership ends when the process closes the handle or exits.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil, "", ErrLockHeld
	}
	if err != nil {
		return nil, "", err
	}
	return &windowsLock{handle: h}, path, nil
}

func (defaultSystem) EnsurePrivateDirectory(path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid
	// Protect the directory from parent grants and propagate the user's
	// access to files and subdirectories, including new snapshots.
	sd, err := windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;OICI;FA;;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(name, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	attrs, err := windows.GetFileAttributes(name)
	if err != nil {
		return err
	}
	if attrs&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return errors.New("expected a private directory, not a file or reparse point")
	}
	actual, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	// Compare the canonical OS serialization, including owner, protection
	// and inheritance flags. Never repair an existing untrusted workspace.
	if actual.String() == "" || actual.String() != sd.String() {
		return errors.New("directory does not have the required user-only access policy")
	}
	return nil
}
