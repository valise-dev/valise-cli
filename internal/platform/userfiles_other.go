//go:build !unix

package platform

import "os"

// readRegularFile reads the file at path. unpack does not write user
// configuration on these systems.
func readRegularFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // unused on these systems; path is the rc file unpack plans to write
}
