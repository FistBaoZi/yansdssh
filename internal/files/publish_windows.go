package files

import "syscall"

// MoveFileW, unlike os.Rename, does not replace an existing destination.
// This also supports removable drives without hard-link support.
func publishNew(tmp, destination string) error {
	from, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return syscall.MoveFile(from, to)
}
