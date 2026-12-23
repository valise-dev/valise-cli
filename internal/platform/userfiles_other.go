//go:build !unix

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// readRegularFile reads the file at path. unpack does not write user
// configuration on these systems.
func readRegularFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // unused on these systems; path is the rc file unpack plans to write
}

// openRegular is not supported on these systems: unpack does not write
// user configuration there.
func openRegular(path string) (*os.File, error) {
	return nil, fmt.Errorf("open %s: %w", path, errors.ErrUnsupported)
}

// readDirNames is not supported on these systems: unpack does not write
// user configuration there.
func readDirNames(path string, _ int) ([]string, error) {
	return nil, fmt.Errorf("read %s: %w", path, errors.ErrUnsupported)
}

// chmodNoFollow is not supported on these systems: unpack does not write
// user configuration there.
func chmodNoFollow(path string, _ fs.FileMode) error {
	return fmt.Errorf("chmod %s: %w", path, errors.ErrUnsupported)
}
