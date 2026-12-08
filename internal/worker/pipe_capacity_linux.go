//go:build linux

package worker

import (
	"os"
	"syscall"
)

// pipeCapacity queries the kernel because a process can resize its output pipe.
func pipeCapacity(pipe *os.File) (int, error) {
	conn, err := pipe.SyscallConn()
	if err != nil {
		return 0, err
	}
	var capacity uintptr
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		capacity, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETPIPE_SZ, 0)
	}); err != nil {
		return 0, err
	}
	if errno != 0 {
		return 0, errno
	}
	return int(capacity), nil
}
