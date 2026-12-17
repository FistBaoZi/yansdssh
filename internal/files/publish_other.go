//go:build !windows

package files

import "os"

// Link creates the final name exclusively. Download removes the temporary
// name after this function returns.
func publishNew(tmp, destination string) error {
	return os.Link(tmp, destination)
}
