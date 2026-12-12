//go:build e2e

package osfixture

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockExclusive(f *os.File) (func(), error) {
	h := windows.Handle(f.Fd())
	var offset windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &offset); err != nil {
		return nil, err
	}
	return func() { _ = windows.UnlockFileEx(h, 0, 1, 0, &offset) }, nil
}
