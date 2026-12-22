package core

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrInUse means another duskshine (the app or the CLI) is running on the same state.
var ErrInUse = errors.New("duskshine is already running on this computer")

// Lock claims dir for this process. Two processes sharing one mesh identity
// would keep kicking each other off the network. The OS drops the lock if we crash.
func Lock(dir string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, ErrInUse
	}
	return func() { f.Close() }, nil
}
