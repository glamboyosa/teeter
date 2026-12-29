package sandbox

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Place returns an empty folder to put the copies of one project in. It is the
// same folder every time, because compilers and test runners name their caches
// after the path of the code. A new folder would make every check start cold.
func Place(root string) (dir string, release func(), err error) {
	sum := sha256.Sum256([]byte(root))
	dir = filepath.Join(os.TempDir(), fmt.Sprintf("teeter-%d-%x", os.Getuid(), sum[:6]))
	if lock := claim(dir); lock != nil {
		return dir, func() { _ = os.RemoveAll(dir); lock.Close() }, nil
	}
	// Another check has it, or the folder is not ours to use.
	dir, err = os.MkdirTemp("", "teeter-")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

// claim locks the folder, or returns nil when it cannot be used safely. The
// name can be guessed, so on a shared machine someone else could have made it.
func claim(dir string) *os.File {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		return nil
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != os.Getuid() {
		return nil
	}
	lock, err := os.Open(dir)
	if err != nil {
		return nil
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil || !isFresh(dir, lock) {
		lock.Close()
		return nil
	}
	return lock
}

// isFresh returns false when the check before this one removed the folder just
// before the lock was taken, or was killed. The tests of a killed check may still
// be running and writing here, so this check goes elsewhere and only cleans up.
func isFresh(dir string, lock *os.File) bool {
	locked, err := lock.Stat()
	if err != nil {
		return false
	}
	if named, err := os.Lstat(dir); err != nil || !os.SameFile(named, locked) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
	return len(entries) == 0
}
