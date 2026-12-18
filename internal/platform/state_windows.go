package platform

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (system defaultSystem) PrepareStateDirectory(path string) error {
	return system.EnsurePrivateDirectory(path)
}

// A status reader must allow the owner to replace the directory entry.
// The open handle continues to refer to one complete revision.
func (defaultSystem) ReadStateFile(path string) ([]byte, error) {
	file, err := openStateReader(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func openStateReader(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	for attempt := 0; ; attempt++ {
		h, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			return os.NewFile(uintptr(h), path), nil
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || attempt == 4 {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		time.Sleep(time.Millisecond << attempt)
	}
}

// Stage and commit in the same directory. Windows cannot fsync a directory
// like Unix, so request write-through on the rename itself.
func (defaultSystem) CommitFile(staged, path string) error {
	err := moveState(staged, path, windows.MOVEFILE_REPLACE_EXISTING)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return err
	}
	// MoveFileEx can reject a destination with open readers even when all
	// readers share deletion. POSIX rename keeps their old handles valid.
	info, statErr := os.Lstat(path)
	if statErr != nil || !info.Mode().IsRegular() {
		return err
	}
	flags := uint32(windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS)
	if info.Mode().Perm()&0200 == 0 {
		// An interrupted revision commit may leave a read-only orphan.
		flags |= windows.FILE_RENAME_IGNORE_READONLY_ATTRIBUTE
	}
	return replaceState(staged, path, flags)
}

func replaceState(staged, path string, flags uint32) error {
	from, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(absolute)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(from, windows.DELETE|windows.SYNCHRONIZE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_WRITE_THROUGH, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	// FILE_RENAME_INFO has a variable-length UTF-16 tail.
	type renameInfo struct {
		Flags  uint32
		Root   windows.Handle
		Length uint32
		Name   [1]uint16
	}
	buf := make([]byte, int(unsafe.Sizeof(renameInfo{}))+2*len(name))
	header := (*renameInfo)(unsafe.Pointer(&buf[0]))
	header.Flags = flags
	header.Length = uint32(2 * (len(name) - 1))
	copy(unsafe.Slice(&header.Name[0], len(name)), name)
	return windows.SetFileInformationByHandle(handle, windows.FileRenameInfoEx, &buf[0], uint32(len(buf)))
}

func moveState(from, to string, flags uint32) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, flags|windows.MOVEFILE_WRITE_THROUGH)
}

func (defaultSystem) RemoveState(path string, recursive bool) error {
	// Retire the live name first. Interrupted cleanup must not leave a JSON
	// record that the next startup can reactivate.
	retired := path + ".retired-" + rand.Text()
	if err := moveState(path, retired, 0); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if recursive {
		return os.RemoveAll(retired)
	}
	return os.Remove(retired)
}
