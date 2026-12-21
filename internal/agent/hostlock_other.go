//go:build !linux && !darwin

package agent

import (
	"errors"
	"os"
)

func holdHostLock(string) (*os.File, error) {
	return nil, errors.New("host lock not supported here")
}
