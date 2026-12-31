//go:build linux || darwin

package post_install

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func tryRuntimeInstallLock(file *os.File) (bool, error) {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func runtimeWindowsBuild() uint32 { return 0 }
