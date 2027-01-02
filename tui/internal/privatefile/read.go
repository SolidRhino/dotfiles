// Package privatefile reads owner-only files outside a Git checkout.
package privatefile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const MaxSize = 16 << 20

var ErrUnsafe = errors.New("private file must be a stable, regular, owner-only file without hardlinks outside the Git checkout (maximum 16 MiB)")

// openParent resolves legitimate ancestor aliases (for example /var on
// Darwin), then walks the physical path using directory descriptors. Do not
// follow any newly substituted symlinks or descend into the checkout inode.
func openParent(repo os.FileInfo, path string) (*os.File, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		if os.IsNotExist(err) {
			// A missing parent does not establish that the intended path
			// is outside the checkout. Check its nearest existing ancestor.
			missing := filepath.Dir(path)
			if missing != path {
				if info, e := os.Lstat(missing); e == nil && info.Mode()&os.ModeSymlink != 0 {
					return nil, ErrUnsafe // Dangling directory alias.
				}
				ancestor, e := openParent(repo, missing)
				if e != nil {
					return nil, e
				}
				ancestor.Close()
				return nil, os.ErrNotExist
			}
		}
		return nil, ErrUnsafe
	}
	dir, err := os.Open("/")
	if err != nil {
		return nil, ErrUnsafe
	}
	for _, name := range strings.Split(strings.TrimPrefix(parent, "/"), "/") {
		if name == "" {
			continue
		}
		info, err := dir.Stat()
		if err != nil || os.SameFile(repo, info) {
			dir.Close()
			return nil, ErrUnsafe
		}
		fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		dir.Close()
		if err != nil {
			return nil, ErrUnsafe
		}
		dir = os.NewFile(uintptr(fd), name)
	}
	info, err := dir.Stat()
	if err != nil || os.SameFile(repo, info) {
		dir.Close()
		return nil, ErrUnsafe
	}
	return dir, nil
}

func valid(st *unix.Stat_t) bool {
	return validDownload(st) && st.Mode&0077 == 0
}

// A downloaded export may be world-readable, but must never be writable by
// other users. Only the explicitly selected export can be secured in-place.
func validDownload(st *unix.Stat_t) bool {
	return st.Mode&unix.S_IFMT == unix.S_IFREG && st.Mode&0022 == 0 &&
		st.Uid == uint32(os.Getuid()) && st.Nlink == 1 && st.Size >= 0 && st.Size <= MaxSize
}

func stable(a, b *unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode &&
		a.Uid == b.Uid && a.Nlink == b.Nlink && a.Size == b.Size &&
		a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// checkPath checks that the original parent still resolves outside the
// checkout and that the directory entry still denotes the opened file.
func checkPath(repo os.FileInfo, path string, parent *os.File, st *unix.Stat_t) bool {
	return checkPathWith(repo, path, parent, st, valid)
}

func checkPathWith(repo os.FileInfo, path string, parent *os.File, st *unix.Stat_t, validate func(*unix.Stat_t) bool) bool {
	current, err := openParent(repo, path)
	if err != nil {
		return false
	}
	defer current.Close()
	a, err := parent.Stat()
	if err != nil {
		return false
	}
	b, err := current.Stat()
	if err != nil || !os.SameFile(a, b) {
		return false
	}
	var entry unix.Stat_t
	return unix.Fstatat(int(current.Fd()), filepath.Base(path), &entry, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		validate(&entry) && stable(st, &entry)
}

// inspect checks both the directory entry and opened descriptor before reading,
// then rechecks them afterwards. The nonblocking open cannot hang if a FIFO
// is substituted. Missing files remain distinguishable for first-time setup.
func inspect(repo os.FileInfo, path string, read, secure bool) ([]byte, error) {
	validate := valid
	if secure {
		validate = validDownload
	}
	path, err := filepath.Abs(path)
	if err != nil || repo == nil || !repo.IsDir() {
		return nil, ErrUnsafe
	}
	parent, err := openParent(repo, path)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	name := filepath.Base(path)
	var before unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil, os.ErrNotExist
		}
		return nil, ErrUnsafe
	}
	if !validate(&before) {
		return nil, ErrUnsafe
	}
	fd, err := unix.Openat(int(parent.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrUnsafe
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || !validate(&opened) || !stable(&before, &opened) ||
		!checkPathWith(repo, path, parent, &opened, validate) {
		return nil, ErrUnsafe
	}
	// Narrow permissions through the already validated descriptor, not a path.
	// Before reading, require the same inode and untouched data after chmod.
	if secure && opened.Mode&0077 != 0 {
		var restricted unix.Stat_t
		if unix.Fchmod(fd, 0600) != nil {
			return nil, ErrUnsafe
		}
		if unix.Fstat(fd, &restricted) != nil || !valid(&restricted) || !checkPath(repo, path, parent, &restricted) || restricted.Dev != opened.Dev || restricted.Ino != opened.Ino || restricted.Size != opened.Size || restricted.Mtim != opened.Mtim {
			return nil, ErrUnsafe
		}
		opened = restricted
	}
	var data []byte
	if read {
		data, err = io.ReadAll(io.LimitReader(file, MaxSize+1))
		if err != nil || len(data) > MaxSize || int64(len(data)) != opened.Size {
			return nil, ErrUnsafe
		}
	}
	var after unix.Stat_t
	if unix.Fstat(fd, &after) != nil || !valid(&after) || !stable(&opened, &after) ||
		!checkPath(repo, path, parent, &after) {
		return nil, ErrUnsafe
	}
	return data, nil
}

// Check validates an existing private file without reading its contents.
func Check(repo os.FileInfo, path string) error {
	_, err := inspect(repo, path, false, false)
	return err
}

// Read reads only a validated, bounded file through its stable descriptor.
func Read(repo os.FileInfo, path string) ([]byte, error) {
	return inspect(repo, path, true, false)
}

// ReadAndSecure restricts an explicitly selected owner-controlled download
// before reading it. All normal private-file checks still apply to the read.
func ReadAndSecure(repo os.FileInfo, path string) ([]byte, error) {
	return inspect(repo, path, true, true)
}
