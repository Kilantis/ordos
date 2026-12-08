//go:build !linux

package memoryguard

import (
	"context"
	"errors"
	"fmt"
	"io"
)

type Guard struct{}

func Start(_ context.Context, mode string, output io.Writer) (*Guard, error) {
	if mode == "off" {
		return nil, nil
	}
	if mode == "observe" {
		fmt.Fprintln(output, "memory-guard: observation unavailable: Linux cgroup v2 is required")
		return nil, nil
	}
	return nil, errors.New("memory guard requires Linux cgroup v2")
}
func (*Guard) Done() <-chan struct{}  { return nil }
func (*Guard) Err() error             { return nil }
func (*Guard) Close()                 {}
func (*Guard) ProtectShell(int) error { return nil }
