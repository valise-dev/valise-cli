//go:build linux && (386 || amd64 || arm)

package platform

// ioctlFlush is TCFLSH, from the generic Linux ioctls
// (asm-generic/ioctls.h). The syscall package does not define it on these
// architectures.
const ioctlFlush = 0x540B
