package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var (
	errPrivate       = errors.New("private file must be a regular owner-only file outside the Git checkout")
	labelPattern     = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,47}$")
	recipientPattern = regexp.MustCompile("^(age1[0-9a-z]{58}|age1pq1[0-9a-z]+)$")
)

// Resolve existing ancestors even when the final file does not exist.
func resolved(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if got, e := filepath.EvalSymlinks(path); e == nil {
		return got, nil
	} else if !os.IsNotExist(e) {
		return "", e
	}
	if _, e := os.Lstat(path); e == nil {
		return "", errors.New("dangling symbolic link")
	} else if !os.IsNotExist(e) {
		return "", e
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", errors.New("cannot resolve path")
	}
	base, err := resolved(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, filepath.Base(path)), nil
}

// Compare physical paths, not spellings such as /var and /private/var on
// Darwin. If either path cannot be resolved, treat it as unsafe.
func inside(root, path string) bool {
	root, err := resolved(root)
	if err != nil {
		return true
	}
	path, err = resolved(path)
	if err != nil {
		return true
	}
	// File identity also handles case-insensitive filesystems, where two
	// different spellings of a checkout can refer to the same directory.
	rootInfo, err := os.Stat(root)
	if err != nil {
		return true
	}
	for {
		info, err := os.Stat(path)
		if err == nil && os.SameFile(rootInfo, info) {
			return true
		}
		if err != nil && !os.IsNotExist(err) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}
func privatePath(root, path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if st, e := os.Lstat(abs); e == nil {
		if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
			return "", errPrivate
		}
	} else if !os.IsNotExist(e) {
		return "", e
	}
	path, err = resolved(abs)
	if err != nil || inside(root, path) {
		return "", errPrivate
	}
	return path, nil
}
func personalPath(root string) (string, error) {
	if path := os.Getenv("DOTFILES_PERSONAL_FILE"); path != "" {
		return privatePath(root, path)
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return privatePath(root, filepath.Join(base, "nix-dotfiles", "personal.json"))
}
func keyPath(root string) (string, error) {
	if path := os.Getenv("SOPS_AGE_KEY_FILE"); path != "" {
		return privatePath(root, path)
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	return privatePath(root, filepath.Join(base, "sops", "age", "keys.txt"))
}
func readPrivate(root, path string) ([]byte, error) {
	p, e := privatePath(root, path)
	if e != nil {
		return nil, e
	}
	return os.ReadFile(p)
}
func backupPath(root, label string) (string, error) {
	if !labelPattern.MatchString(label) {
		return "", errors.New("use a neutral label of 1–48 lowercase letters, digits or hyphens")
	}
	// A symlink in an ancestor of the checkout is legitimate, but the
	// personal directory itself may never redirect outside the checkout.
	root, err := resolved(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "personal")
	got, err := resolved(dir)
	if err != nil || got != dir {
		return "", errors.New("backup directory must not be a symlink")
	}
	if st, e := os.Lstat(dir); e == nil && !st.IsDir() {
		return "", errors.New("backup path is not a directory")
	} else if e != nil && !os.IsNotExist(e) {
		return "", e
	}
	p := filepath.Join(dir, label+".json.enc")
	if st, e := os.Lstat(p); e == nil && !st.Mode().IsRegular() {
		return "", errors.New("backup must be a regular file")
	} else if e != nil && !os.IsNotExist(e) {
		return "", e
	}
	return p, nil
}
func listBackups(root string) ([]string, error) {
	if _, err := backupPath(root, "check"); err != nil {
		return nil, err
	}
	items, err := os.ReadDir(filepath.Join(root, "personal"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, item := range items {
		if item.Type().IsRegular() && strings.HasSuffix(item.Name(), ".json.enc") {
			label := strings.TrimSuffix(item.Name(), ".json.enc")
			if labelPattern.MatchString(label) {
				names = append(names, label)
			}
		}
	}
	return names, nil
}

// Write with restricted permissions and an atomic no-clobber create.
// Replacements require an exact snapshot of the previous contents.
func atomicWrite(path string, data, previous []byte, replace bool) error {
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".dotfiles-private-*")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if !replace {
		return os.Link(tmp, path)
	}
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return errors.New("destination changed; retry")
	}
	old, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(old, previous) {
		return errors.New("destination changed; retry")
	}
	return os.Rename(tmp, path)
}

func capture(root, name string, env []string, input []byte, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = root
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(input)
	// Never log a subprocess error containing decrypted or key material.
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s failed (check installation, file format or key access)", name)
	}
	return out, nil
}
func keyEnv(root string) ([]string, error) {
	path, err := keyPath(root)
	if err != nil {
		return nil, err
	}
	env := withoutEnv(os.Environ(), "SOPS_AGE_KEY_FILE", "SOPS_AGE_KEY", "SOPS_AGE_KEY_CMD")
	return append(env, "SOPS_AGE_KEY_FILE="+path), nil
}
func withoutEnv(env []string, names ...string) []string {
	var out []string
	for _, v := range env {
		keep := true
		for _, name := range names {
			if strings.HasPrefix(v, name+"=") {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, v)
		}
	}
	return out
}
func recipients(raw string) ([]string, error) {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	seen := map[string]bool{}
	var out []string
	for _, part := range parts {
		if len(part) > 4096 || !recipientPattern.MatchString(part) {
			return nil, errors.New("expected age public recipients (age1… or age1pq1…)")
		}
		if !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("at least one public age recipient is required")
	}
	return out, nil
}
func publicRecipients(root, path string) ([]string, error) {
	if _, e := readPrivate(root, path); e != nil {
		return nil, e
	}
	out, e := capture(root, "age-keygen", nil, nil, "-y", path)
	if e != nil {
		return nil, e
	}
	return recipients(strings.Join(strings.Fields(string(out)), ","))
}
func validateEnvelope(data []byte) error {
	var envelope map[string]json.RawMessage
	if e := json.Unmarshal(data, &envelope); e != nil || len(envelope) != 2 {
		return errors.New("not a whole-file SOPS binary envelope")
	}
	var encrypted string
	var meta map[string]json.RawMessage
	if json.Unmarshal(envelope["data"], &encrypted) != nil || !strings.HasPrefix(encrypted, "ENC[AES256_GCM,") || json.Unmarshal(envelope["sops"], &meta) != nil || len(meta["age"]) < 3 || len(meta["mac"]) < 5 {
		return errors.New("not a whole-file SOPS age envelope")
	}
	return nil
}
func encrypt(root string, data []byte, keys []string) ([]byte, error) {
	env, e := keyEnv(root)
	if e != nil {
		return nil, e
	}
	// An explicit age recipient list and binary input hide even JSON field names.
	out, e := capture(root, "sops", env, data, "encrypt", "--input-type", "binary", "--output-type", "json", "--age", strings.Join(keys, ","), "/dev/stdin")
	if e != nil {
		return nil, e
	}
	if e = validateEnvelope(out); e != nil {
		return nil, e
	}
	return out, nil
}
func decrypt(root string, data []byte) ([]byte, error) {
	if e := validateEnvelope(data); e != nil {
		return nil, e
	}
	env, e := keyEnv(root)
	if e != nil {
		return nil, e
	}
	return capture(root, "sops", env, data, "decrypt", "--input-type", "json", "--output-type", "binary", "/dev/stdin")
}

// Darwin uses LocalHostName because that is the value nix-darwin selects.
// Linux uses the kernel hostname. Never query or propagate the other source.
func hostnameForOS(goos string, darwinHostname, linuxHostname func() (string, error)) (string, string, error) {
	var hostname, system string
	var err error
	switch goos {
	case "darwin":
		system = "Darwin"
		hostname, err = darwinHostname()
	case "linux":
		system = "Linux"
		hostname, err = linuxHostname()
	default:
		return "", "", errors.New("unsupported operating system")
	}
	if err != nil {
		return "", "", err
	}
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		return "", "", errors.New("empty hostname")
	}
	return hostname, system, nil
}

func localIdentity(root string) (string, string, string, error) {
	u, err := capture(root, "id", nil, nil, "-un")
	if err != nil {
		return "", "", "", err
	}
	hostname, system, err := hostnameForOS(runtime.GOOS, func() (string, error) {
		out, err := capture(root, "scutil", nil, nil, "--get", "LocalHostName")
		return string(out), err
	}, os.Hostname)
	if err != nil {
		return "", "", "", err
	}
	return strings.TrimSpace(string(u)), hostname, system, nil
}
func validatePersonal(root string, data []byte, rebind bool) ([]byte, error) {
	user, host, system, e := localIdentity(root)
	if e != nil {
		return nil, e
	}
	if rebind {
		var obj map[string]json.RawMessage
		if e = json.Unmarshal(data, &obj); e != nil || obj == nil {
			return nil, errors.New("invalid personal configuration")
		}
		obj["username"], _ = json.Marshal(user)
		obj["hostname"], _ = json.Marshal(host)
		data, e = json.Marshal(obj)
		if e != nil {
			return nil, e
		}
	}
	tmp, e := os.MkdirTemp("", "dotfiles-validate-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(tmp)
	if inside(root, tmp) {
		return nil, errors.New("temporary directory must be outside the Git checkout")
	}
	path := filepath.Join(tmp, "personal.json")
	if e = os.WriteFile(path, data, 0600); e != nil {
		return nil, e
	}
	normal := filepath.Join(tmp, "normalized.json")
	_, e = capture(root, "python3", nil, nil, filepath.Join(root, "scripts", "validate-personal.py"), path, root, user, system, normal)
	if e != nil {
		return nil, errors.New("personal configuration failed validation (check schemaVersion, profile, current user and hostname, public Git key, SSH aliases and app inventories)")
	}
	return os.ReadFile(normal)
}
