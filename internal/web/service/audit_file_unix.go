//go:build !windows

package service

import (
	"errors"
	"os"
	"syscall"
)

func restrictAuditFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(owner.Uid) != uint64(os.Geteuid()) {
		return errors.New("audit files must be owned by the panel service account")
	}
	return f.Chmod(0o600)
}
