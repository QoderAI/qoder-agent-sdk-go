//go:build !linux && !darwin && !windows

package post_install

import (
	"errors"
	"fmt"
	"os"
)

func tryRuntimeInstallLock(*os.File) (bool, error) {
	return false, fmt.Errorf("managed runtime file locking: %w", errors.ErrUnsupported)
}

func runtimeWindowsBuild() uint32 { return 0 }
