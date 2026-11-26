//go:build !linux && !darwin

package platform

import "os"

// ExitSignal reports no signal on systems valise does not run programs on.
func ExitSignal(error) (sig os.Signal, ok bool) {
	return nil, false
}
