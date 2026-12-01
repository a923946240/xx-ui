//go:build !windows

package audit

import (
	"fmt"
	"os"
	"syscall"
)

func fileIdentity(f *os.File) (string, error) {
	i, e := f.Stat()
	if e != nil {
		return "", e
	}
	s, ok := i.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("file identity unsupported")
	}
	return fmt.Sprintf("%x:%x", s.Dev, s.Ino), nil
}
