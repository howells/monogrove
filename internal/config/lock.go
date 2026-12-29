package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrLocked means another Monogrove process has the lock.
var ErrLocked = errors.New("another Monogrove process is busy with this")

// Lock takes a named lock shared by every Monogrove process, waiting for it if
// another has it. The system releases it if the process dies.
func Lock(name string) (release func(), err error) { return lock(name, syscall.LOCK_EX) }

// TryLock is Lock without the wait. It returns ErrLocked instead.
func TryLock(name string) (release func(), err error) {
	return lock(name, syscall.LOCK_EX|syscall.LOCK_NB)
}

func lock(name string, how int) (release func(), err error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}
	path = filepath.Join(filepath.Dir(path), name+".lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), how); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	return func() { file.Close() }, nil
}
