//go:build unix

package index

import (
	"os"
	"syscall"
)

func lockFile(file *os.File) error {
	for {
		err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch err {
		case syscall.EINTR: // A signal, for example one of the Go runtime.
			continue
		case syscall.EWOULDBLOCK:
			return errHeld
		}
		return err
	}
}

func unlockFile(file *os.File) { syscall.Flock(int(file.Fd()), syscall.LOCK_UN) }
