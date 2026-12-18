package platform

import (
	"crypto/rand"
	"os"

	"golang.org/x/sys/windows"
)

func (system defaultSystem) PrepareStateDirectory(path string) error {
	return system.EnsurePrivateDirectory(path)
}

// Stage and commit in the same directory. Windows cannot fsync a directory
// like Unix, so request write-through on the rename itself.
func (defaultSystem) CommitFile(staged, path string) error {
	return moveState(staged, path, windows.MOVEFILE_REPLACE_EXISTING)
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
