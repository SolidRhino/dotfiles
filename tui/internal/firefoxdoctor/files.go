package firefoxdoctor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

var errUnsafe = errors.New("unsafe or unavailable Firefox metadata")

func boundedRead(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errUnsafe
	}
	return data, nil
}

type directory struct{ fd int }

func (d *directory) Close() error { return unix.Close(d.fd) }

func (d *directory) openDir(name string) (*directory, error) {
	fd, err := unix.Openat(d.fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errUnsafe
	}
	return &directory{fd}, nil
}

// Open each component relative to the already-open parent directory. Holding
// directory descriptors prevents redirected ancestors from being followed if
// a directory is swapped after it has been checked.
func (d *directory) descend(parts ...string) (*directory, error) {
	current, err := d.openDir(".")
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		next, err := current.openDir(part)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

func openAbsoluteDir(path string) (*directory, error) {
	if !filepath.IsAbs(path) {
		return nil, errUnsafe
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errUnsafe
	}
	root := &directory{fd}
	defer root.Close()
	path = strings.TrimPrefix(filepath.Clean(path), "/")
	if path == "" {
		return root.openDir(".")
	}
	return root.descend(strings.Split(path, "/")...)
}

func (d *directory) readRegular(name string, limit int64) ([]byte, error) {
	var before, after unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil ||
		before.Mode&unix.S_IFMT != unix.S_IFREG || before.Size > limit {
		return nil, errUnsafe
	}
	fd, err := unix.Openat(d.fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errUnsafe
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if err := unix.Fstat(fd, &after); err != nil || after.Mode&unix.S_IFMT != unix.S_IFREG ||
		after.Size > limit || before.Dev != after.Dev || before.Ino != after.Ino {
		return nil, errUnsafe
	}
	return boundedRead(file, limit)
}

func (d *directory) readUTF8(name string, limit int64) ([]byte, error) {
	data, err := d.readRegular(name, limit)
	if err != nil || !utf8.Valid(data) {
		return nil, errUnsafe
	}
	return data, nil
}

func readCanonicalRegular(path string, limit int64) ([]byte, error) {
	dir, err := openAbsoluteDir(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.readRegular(filepath.Base(path), limit)
}

func (d *directory) readRegistry(rootPath, storeRoot string) ([]byte, error) {
	data, err := d.readUTF8("profiles.ini", registryLimit)
	if err == nil {
		return data, nil
	}
	// The generated Home Manager profiles.ini may link to the immutable Nix
	// store. No other profile data or registry symlink target is permitted.
	var stat unix.Stat_t
	if unix.Fstatat(d.fd, "profiles.ini", &stat, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		stat.Mode&unix.S_IFMT != unix.S_IFLNK {
		return nil, errUnsafe
	}
	buffer := make([]byte, 16*1024)
	n, err := unix.Readlinkat(d.fd, "profiles.ini", buffer)
	if err != nil || n >= len(buffer) {
		return nil, errUnsafe
	}
	target := string(buffer[:n])
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootPath, target)
	}
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, errUnsafe
	}
	rel, err := filepath.Rel(storeRoot, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil, errUnsafe
	}
	data, err = readCanonicalRegular(resolved, registryLimit)
	if err != nil || !utf8.Valid(data) {
		return nil, errUnsafe
	}
	return data, nil
}

func selectedProfile(home string) (*directory, error) {
	abs, err := filepath.Abs(home)
	if err != nil {
		return nil, errUnsafe
	}
	// A user's explicit home path may itself have aliases (e.g. /tmp on macOS).
	// After resolving that boundary, never traverse redirected descendants.
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, errUnsafe
	}
	homeDir, err := openAbsoluteDir(canonical)
	if err != nil {
		return nil, err
	}
	defer homeDir.Close()
	root, err := homeDir.descend("Library", "Application Support", "Firefox")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	profiles, err := root.openDir("Profiles")
	if err != nil {
		return nil, err
	}
	defer profiles.Close()
	registry, err := root.readRegistry(filepath.Join(canonical, "Library", "Application Support", "Firefox"), "/nix/store")
	if err != nil || !managedProfile(registry) {
		return nil, errUnsafe
	}
	return profiles.openDir("default")
}

// Only a unique explicitly selected managed profile is safe to inspect. This
// supports the single-line INI format Firefox/Home Manager writes, including
// case-insensitive option names, comments, and DEFAULT inherited values.
// Reject duplicate sections/options or malformed lines rather than guessing.
func managedProfile(data []byte) bool {
	sections := map[string]map[string]string{}
	current := ""
	previousIndent := -1
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		// A deeper-indented line after an option is an INI continuation,
		// never a new standalone managed-profile option.
		if previousIndent >= 0 && indent > previousIndent {
			return false
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			previousIndent = -1
			current = line[1 : len(line)-1]
			if current == "" || sections[current] != nil {
				return false
			}
			sections[current] = map[string]string{}
			continue
		}
		i := strings.IndexAny(line, "=:")
		if current == "" || i <= 0 {
			return false
		}
		key := strings.ToLower(strings.TrimSpace(line[:i]))
		if _, exists := sections[current][key]; exists || key == "" {
			return false
		}
		sections[current][key] = strings.TrimSpace(line[i+1:])
		previousIndent = indent
	}
	count := 0
	valid := false
	for name, section := range sections {
		if !strings.HasPrefix(name, "Profile") {
			continue
		}
		get := func(key string) string {
			if value, ok := section[key]; ok {
				return value
			}
			return sections["DEFAULT"][key]
		}
		if get("default") == "1" {
			count++
			valid = get("isrelative") == "1" && get("path") == "Profiles/default"
		}
	}
	return count == 1 && valid
}

func readPolicy(fixture string) ([]byte, error) {
	if fixture != "" {
		// The fixture is an explicitly provided file; resolve only its parent,
		// then refuse links/non-regular files at the leaf.
		abs, err := filepath.Abs(fixture)
		if err != nil {
			return nil, errUnsafe
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
		if err != nil {
			return nil, errUnsafe
		}
		return readCanonicalRegular(filepath.Join(parent, filepath.Base(abs)), policyLimit)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/defaults", "export", "org.mozilla.firefox", "-")
	cmd.Stderr = io.Discard
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, errUnsafe
	}
	data, err := boundedRead(pipe, policyLimit)
	pipe.Close()
	if err != nil {
		cancel()
	}
	if cmd.Wait() != nil || err != nil || len(bytes.TrimSpace(data)) == 0 {
		return nil, errUnsafe
	}
	return data, nil
}
