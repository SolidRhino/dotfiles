package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"syscall"
)

func initialPersonal(username, hostname, system string) ([]byte, error) {
	casks := []string{}
	switch system {
	case "Darwin":
		casks = []string{"setapp", "visual-studio-code"}
	case "Linux":
	default:
		return nil, errors.New("unsupported operating system")
	}
	// The draft deliberately fails validation until the user supplies a real
	// Git identity and explicitly switches the profile to personal.
	data, err := json.MarshalIndent(map[string]any{
		"schemaVersion": 1,
		"profile":       "example",
		"username":      username,
		"hostname":      hostname,
		"git":           map[string]string{"name": "", "email": "", "publicSigningKey": ""},
		"sshHosts":      map[string]string{},
		"firefox":       map[string]bool{"skipTermsOfUse": false},
		"homebrew": map[string]any{
			"casks":      casks,
			"setappApps": []string{},
			"masApps":    map[string]int{},
		},
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func controlledDirectory(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid()) &&
		info.IsDir() && info.Mode().Perm()&0022 == 0
}

// Record the nearest existing owner-controlled directory before invoking
// external identity commands. A later replacement is not an approved path.
func initAncestor(path string) (string, os.FileInfo, error) {
	for {
		info, err := os.Lstat(path)
		if err == nil {
			if !controlledDirectory(info) {
				return "", nil, errors.New("init requires an owner-controlled directory")
			}
			return path, info, nil
		}
		if !os.IsNotExist(err) || filepath.Dir(path) == path {
			return "", nil, errPrivate
		}
		path = filepath.Dir(path)
	}
}

// Walk the canonical absolute path one component at a time with openat and
// O_NOFOLLOW. Canonicalization happens in personalPath (including macOS
// system aliases such as /var); a newly substituted symlink is never used.
// Compare physical checkout identity at every opened ancestor.
func openInitDirectory(path, ancestor string, expected, checkout os.FileInfo) (*os.File, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), "/")
	current := "/"
	passed := false
	for _, name := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if name == "" {
			continue
		}
		if passed {
			// A previously absent component must be created by us; a
			// concurrent creator, even of a directory, is not trusted.
			if err := unix.Mkdirat(int(dir.Fd()), name, 0700); err != nil {
				dir.Close()
				return nil, err
			}
		}
		nextFD, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		dir.Close()
		if err != nil {
			return nil, err
		}
		current = filepath.Join(current, name)
		dir = os.NewFile(uintptr(nextFD), current)
		info, err := dir.Stat()
		if err != nil || os.SameFile(info, checkout) {
			dir.Close()
			return nil, errPrivate
		}
		if current == ancestor {
			if !os.SameFile(info, expected) || !controlledDirectory(info) {
				dir.Close()
				return nil, errors.New("init directory changed")
			}
			passed = true
		} else if passed && !controlledDirectory(info) {
			dir.Close()
			return nil, errors.New("init directory changed")
		}
	}
	if !passed {
		dir.Close()
		return nil, errors.New("init directory changed")
	}
	return dir, nil
}

func initPersonal(root string, c console) error {
	path, err := personalPath(root)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("personal configuration already exists; use edit or restore")
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(path)
	ancestor, expected, err := initAncestor(parent)
	if err != nil {
		return err
	}
	checkout, err := os.Stat(root)
	if err != nil {
		return err
	}
	user, host, system, err := localIdentity(root)
	if err != nil {
		return err
	}
	data, err := initialPersonal(user, host, system)
	if err != nil {
		return err
	}
	dir, err := openInitDirectory(parent, ancestor, expected, checkout)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Recheck the pathname against the anchored directory immediately before
	// creating anything, and verify that the checkout itself did not change.
	opened, err := dir.Stat()
	current, pathErr := os.Lstat(parent)
	currentCheckout, checkoutErr := os.Stat(root)
	currentPath, resolveErr := personalPath(root)
	if resolveErr != nil || currentPath != path || err != nil || pathErr != nil || checkoutErr != nil ||
		!os.SameFile(opened, current) || !os.SameFile(checkout, currentCheckout) ||
		!controlledDirectory(opened) || inside(root, parent) {
		return errors.New("init directory changed or is inside the Git checkout")
	}
	name := filepath.Base(path)
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), name)
	err = file.Chmod(0600)
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		_ = unix.Unlinkat(int(dir.Fd()), name, 0)
		return errors.New("could not write new personal configuration")
	}
	fmt.Fprintf(c.out, "Created private personal configuration draft: %s\n", path)
	fmt.Fprintln(c.out, "Open this file in a local text editor. Review the username, hostname and inventories, enter your Git identity and set profile to personal.")
	fmt.Fprintln(c.out, "The draft is not activatable until configured and validated. No system activation performed.")
	return nil
}
