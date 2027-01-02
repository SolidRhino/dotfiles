package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func testRepo(t *testing.T) string {
	t.Helper()
	root, e := filepath.Abs("..")
	if e != nil {
		t.Fatal(e)
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		t.Fatal(e)
	}
	return root
}
func fixture(t *testing.T, root string) []byte {
	t.Helper()
	raw, e := os.ReadFile(filepath.Join(root, "identity.json"))
	if e != nil {
		t.Fatal(e)
	}
	var obj map[string]any
	if e = json.Unmarshal(raw, &obj); e != nil {
		t.Fatal(e)
	}
	u, h, _, e := localIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	obj["profile"] = "personal"
	obj["username"] = u
	obj["hostname"] = h
	obj["git"] = map[string]string{"name": "Fictional Private Name", "email": "fake-private@example.invalid", "publicSigningKey": ""}
	data, e := json.MarshalIndent(obj, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	return append(data, '\n')
}
func TestMenuNavigationAndConfirmation(t *testing.T) {
	m := model{group: -1, width: 80, height: 24}
	step := func(k tea.KeyMsg) {
		next, cmd := m.Update(k)
		if cmd != nil {
			t.Fatal("unexpected action launched")
		}
		m = next.(model)
	}
	step(tea.KeyMsg{Type: tea.KeyDown})
	step(tea.KeyMsg{Type: tea.KeyEnter})
	if m.group != 1 {
		t.Fatal(m)
	}
	step(tea.KeyMsg{Type: tea.KeyDown})
	step(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.confirm || !strings.Contains(m.View(), "Confirm Generate local key") {
		t.Fatal("missing explicit confirmation")
	}
	step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.confirm {
		t.Fatal("cancel failed")
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	if m.group != -1 {
		t.Fatal("back failed")
	}
}
func TestSimplifiedMenus(t *testing.T) {
	want := []string{"Configuration", "Backup & Recovery", "System"}
	if len(sections) != len(want) {
		t.Fatal("unexpected number of menus")
	}
	seen := map[string]bool{}
	for i, section := range sections {
		if section.title != want[i] {
			t.Fatal("unexpected menu", section.title)
		}
		for _, item := range section.entries {
			if seen[item.action] {
				t.Fatal("duplicate action", item.action)
			}
			seen[item.action] = true
		}
	}
	for _, action := range []string{"machines", "edit", "init", "apps", "key-status", "key-generate", "key-import", "encrypt", "verify", "restore", "firefox-backup", "firefox-update", "firefox-guided-backup", "firefox-restore", "check", "sync", "build", "diff", "switch", "doctor", "inputs", "update", "clean", "git-status"} {
		if !seen[action] {
			t.Fatal("missing action", action)
		}
	}
}

func TestBackupPicker(t *testing.T) {
	root := t.TempDir()
	m := model{root: root, self: "dotfiles-manager", group: 1, cursor: 4, width: 80, height: 24}
	step := func(k tea.KeyMsg) tea.Cmd {
		next, cmd := m.Update(k)
		m = next.(model)
		return cmd
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	down := tea.KeyMsg{Type: tea.KeyDown}
	up := tea.KeyMsg{Type: tea.KeyUp}
	esc := tea.KeyMsg{Type: tea.KeyEsc}
	if cmd := step(enter); cmd != nil || len(m.backupChoices) != 0 || !strings.Contains(m.status, "No encrypted backups") {
		t.Fatal("empty list did not give safe guidance")
	}
	dir := filepath.Join(root, "personal")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(name string) {
		if e := os.WriteFile(filepath.Join(dir, name), []byte("test fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("macbook.json.enc")
	write("not-a-backup.txt")
	write("Invalid.json.enc")
	if e := os.Symlink(filepath.Join(dir, "macbook.json.enc"), filepath.Join(dir, "alias.json.enc")); e != nil {
		t.Fatal(e)
	}
	if cmd := step(enter); cmd != nil || len(m.backupChoices) != 1 || !strings.Contains(m.View(), "> macbook") {
		t.Fatal("single valid backup not preselected")
	}
	if cmd := step(down); cmd != nil || m.backupCursor != 0 {
		t.Fatal("cursor moved beyond single backup")
	}
	if cmd := step(esc); cmd != nil || len(m.backupChoices) != 0 || m.cursor != 4 {
		t.Fatal("picker cancellation failed")
	}
	write("server.json.enc")
	if cmd := step(enter); cmd != nil || len(m.backupChoices) != 2 || m.backupChoices[0] != "macbook" || m.backupChoices[1] != "server" {
		t.Fatal("valid backups not listed in label order")
	}
	step(down)
	step(down)
	if m.backupCursor != 1 || !strings.Contains(m.View(), "> server") {
		t.Fatal("multiple-backup navigation failed")
	}
	step(up)
	if m.backupCursor != 0 {
		t.Fatal("up navigation failed")
	}
	if cmd := step(enter); cmd == nil || m.confirm || len(m.backupChoices) != 0 || m.backupLabel != "" {
		t.Fatal("verify should launch the exact selected backup and reset picker")
	}
	step(down) // Restore remains the next item.
	step(enter)
	step(down)
	if cmd := step(enter); cmd != nil || !m.confirm || m.backupLabel != "server" || !strings.Contains(m.View(), "Confirm Restore encrypted backup (server)?") {
		t.Fatal("restore confirmation omitted selected label")
	}
	if cmd := step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}}); cmd != nil || m.confirm || m.backupLabel != "" {
		t.Fatal("restore cancellation did not clear selection")
	}
	step(enter)
	step(enter)
	if cmd := step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}); cmd == nil || m.confirm || m.backupLabel != "" {
		t.Fatal("confirmed restore did not launch")
	}
}

func TestAgeKeyPathAcrossFirstActivation(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("SOPS_AGE_KEY_FILE", "")
	t.Setenv("DOTFILES_PERSONAL_FILE", "")

	// A fresh Mac must behave the same as Linux and as the first HM session.
	want := filepath.Join(home, ".config", "sops", "age", "keys.txt")
	for _, goos := range []string{"darwin", "linux"} {
		before, err := keyPathForOS(root, goos)
		expected, pathErr := resolved(want)
		if err != nil || pathErr != nil || before != expected {
			t.Fatal("wrong age key path before activation", err, pathErr)
		}
	}
	personal, err := personalPath(root)
	expectedPersonal, pathErr := resolved(filepath.Join(home, ".config", "nix-dotfiles", "personal.json"))
	if err != nil || pathErr != nil || personal != expectedPersonal {
		t.Fatal("personal config and key do not share the XDG base", err, pathErr)
	}

	// Generate only a disposable key and prove that the manager's actual
	// SOPS encrypt/decrypt round-trip survives the environment change.
	if err := os.MkdirAll(filepath.Dir(want), 0700); err != nil {
		t.Fatal(err)
	}
	recipients := makeKey(t, root, want)
	plain := []byte("synthetic recovery fixture")
	cipher, err := encrypt(root, plain, recipients)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	after, err := keyPath(root)
	expected, pathErr := resolved(want)
	if err != nil || pathErr != nil || after != expected {
		t.Fatal("age key path changed after activation", err, pathErr)
	}
	got, err := decrypt(root, cipher)
	if err != nil || !bytes.Equal(plain, got) {
		t.Fatal("backup recovery failed after activation", err)
	}
}

func TestLegacyDarwinAgeKeyPath(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("SOPS_AGE_KEY_FILE", "")
	legacy := filepath.Join(home, "Library", "Application Support", "sops", "age", "keys.txt")
	preferred := filepath.Join(home, ".config", "sops", "age", "keys.txt")
	writeFixture := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("inert key location fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkPath := func(path string) {
		t.Helper()
		want, err := resolved(path)
		got, keyErr := keyPathForOS(root, "darwin")
		if err != nil || keyErr != nil || got != want {
			t.Fatal("did not preserve selected age key path", err, keyErr)
		}
	}
	writeFixture(legacy)
	checkPath(legacy)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	checkPath(legacy)
	if _, err := os.Lstat(preferred); !os.IsNotExist(err) {
		t.Fatal("legacy key unexpectedly migrated")
	}

	// The file may not be a symlink or accessible to other users.
	if err := os.Chmod(legacy, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := keyPathForOS(root, "darwin"); err == nil {
		t.Fatal("accepted unsafe legacy age key")
	}
	if err := os.Chmod(legacy, 0600); err != nil {
		t.Fatal(err)
	}

	// Never decide between separately stored keys. An explicit override
	// remains authoritative even if both candidates or a custom XDG exist.
	writeFixture(preferred)
	if _, err := keyPathForOS(root, "darwin"); err == nil || !strings.Contains(err.Error(), "SOPS_AGE_KEY_FILE") {
		t.Fatal("distinct key files were not rejected with explicit override guidance")
	}
	t.Setenv("SOPS_AGE_KEY_FILE", legacy)
	checkPath(legacy)
	t.Setenv("SOPS_AGE_KEY_FILE", preferred)
	checkPath(preferred)
	t.Setenv("SOPS_AGE_KEY_FILE", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "custom-config"))
	checkPath(legacy)
	custom := filepath.Join(home, "custom-config", "sops", "age", "keys.txt")
	writeFixture(custom)
	if _, err := keyPathForOS(root, "darwin"); err == nil {
		t.Fatal("custom XDG and legacy key collision was silently accepted")
	}
	// Linux must only use its XDG path, never inspect the macOS location.
	got, err := keyPathForOS(root, "linux")
	want, pathErr := resolved(custom)
	if err != nil || pathErr != nil || got != want {
		t.Fatal("wrong Linux XDG key path", err, pathErr)
	}
	for _, path := range []string{legacy, preferred, custom} {
		st, err := os.Lstat(path)
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("existing key file changed", err)
		}
	}
}

func TestLegacyAgeKeyAlias(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	legacyBase := filepath.Join(home, "Library", "Application Support")
	legacy := filepath.Join(legacyBase, "sops", "age", "keys.txt")
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("inert key location fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	// An alias in an ancestor directory still identifies one actual file.
	// Keep it usable instead of reporting two conflicting identities.
	config := filepath.Join(home, ".config")
	if err := os.Symlink(legacyBase, config); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("SOPS_AGE_KEY_FILE", "")
	got, err := keyPathForOS(root, "darwin")
	want, pathErr := resolved(legacy)
	if err != nil || pathErr != nil || got != want {
		t.Fatal("same physical age key was treated as a collision", err, pathErr)
	}
}

func TestPathsAndAtomicWrites(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if e := os.Mkdir(repo, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := privatePath(repo, filepath.Join(repo, "keys.txt")); e == nil {
		t.Fatal("key path in checkout accepted")
	}
	if _, e := backupPath(repo, "../oops"); e == nil {
		t.Fatal("traversal accepted")
	}
	p := filepath.Join(dir, "config", "file")
	if e := atomicWrite(p, []byte("one"), nil, false); e != nil {
		t.Fatal(e)
	}
	st, e := os.Stat(p)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("file not owner-only", e)
	}
	if e = atomicWrite(p, []byte("two"), nil, false); e == nil {
		t.Fatal("overwrote a file")
	}
	if e = atomicWrite(p, []byte("two"), []byte("stale"), true); e == nil {
		t.Fatal("overwrote changed contents")
	}
	if e = atomicWrite(p, []byte("two"), []byte("one"), true); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = privatePath(repo, p); e == nil {
		t.Fatal("accepted loose permissions")
	}
	if e = os.Symlink(filepath.Dir(p), filepath.Join(repo, "personal")); e != nil {
		t.Fatal(e)
	}
	if _, e = backupPath(repo, "host"); e == nil {
		t.Fatal("accepted symlink backup dir")
	}
}

func TestReadPrivateRejectsUnsafeInput(t *testing.T) {
	for _, kind := range []string{"hardlink", "symlink", "insecure-mode", "directory", "fifo", "oversize", "inside-ancestor", "foreign-owner"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			repo := filepath.Join(base, "repo")
			if err := os.Mkdir(repo, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(base, "private")
			// All input is synthetic; the hardlink aliases a file in a fake checkout.
			content := []byte("inert private fixture")
			switch kind {
			case "hardlink":
				target := filepath.Join(repo, "tracked")
				if err := os.WriteFile(target, content, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(target, path); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := filepath.Join(base, "target")
				if err := os.WriteFile(target, content, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(path, 0600); err != nil {
					t.Fatal(err)
				}
			case "inside-ancestor":
				alias := filepath.Join(base, "alias")
				if err := os.Symlink(repo, alias); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(alias, "private")
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "insecure-mode":
					if err := os.Chmod(path, 0644); err != nil {
						t.Fatal(err)
					}
				case "oversize":
					if err := os.Truncate(path, (16<<20)+1); err != nil {
						t.Fatal(err)
					}
				case "foreign-owner":
					if err := os.Chown(path, os.Getuid()+1, os.Getgid()); err != nil {
						t.Skip("requires permission to change fixture owner")
					}
				}
			}
			if got, err := readPrivate(repo, path); err == nil || got != nil {
				t.Fatalf("unsafe %s input accepted", kind)
			}
		})
	}
}

func TestReadPrivateValidAliasAndMissing(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	state := filepath.Join(base, "state")
	for _, path := range []string{repo, state} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := readPrivate(repo, filepath.Join(repo, "missing", "private")); err == nil || os.IsNotExist(err) {
		t.Fatal("missing input inside the checkout must be rejected as unsafe", err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(alias, "private")
	if _, err := readPrivate(repo, path); !os.IsNotExist(err) {
		t.Fatal("missing private input must remain recognizable", err)
	}
	content := []byte("inert private fixture")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readPrivate(repo, path)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatal("valid ancestor alias rejected", err)
	}
}

func TestKeyPathRejectsHardlink(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(repo, "tracked")
	if err := os.WriteFile(target, []byte("inert fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "key")
	if err := os.Link(target, path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SOPS_AGE_KEY_FILE", path)
	if _, err := keyPath(repo); err == nil {
		t.Fatal("hardlinked age key accepted")
	}
}

// macOS exposes temporary files via /var -> /private/var. Reproduce the
// alias even on Linux to ensure a private key cannot slip into Git.
func TestSymlinkedCheckoutAncestor(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	repo := filepath.Join(real, "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	aliasRepo := filepath.Join(alias, "repo")
	for _, root := range []string{repo, aliasRepo} {
		for _, path := range []string{filepath.Join(repo, "keys.txt"), filepath.Join(aliasRepo, "keys.txt")} {
			if _, err := privatePath(root, path); err == nil {
				t.Fatal("accepted private key inside aliased checkout")
			}
		}
		if _, err := privatePath(root, filepath.Join(real, "keys.txt")); err != nil {
			t.Fatal("rejected private file outside checkout", err)
		}
		want, err := resolved(filepath.Join(repo, "personal", "host.json.enc"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := backupPath(root, "host")
		if err != nil || got != want {
			t.Fatal("rejected valid encrypted backup through ancestor alias", err)
		}
	}
	// Case variants are aliases on case-insensitive volumes (usually macOS).
	upperRepo := filepath.Join(real, "REPO")
	if info, err := os.Stat(upperRepo); err == nil {
		original, err := os.Stat(repo)
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(original, info) {
			if _, err := privatePath(repo, filepath.Join(upperRepo, "keys.txt")); err == nil {
				t.Fatal("accepted private key through case-variant checkout")
			}
		}
	}
	// A symlink at the actual backup directory is still prohibited.
	if err := os.Symlink(real, filepath.Join(repo, "personal")); err != nil {
		t.Fatal(err)
	}
	if _, err := backupPath(aliasRepo, "host"); err == nil {
		t.Fatal("accepted redirected backup directory")
	}
}

func TestHostnameForOS(t *testing.T) {
	failure := errors.New("hostname lookup failed")
	for _, tc := range []struct {
		name, goos, result, wantHost, wantSystem string
		lookupErr                                error
		wantErr                                  bool
	}{
		{name: "darwin", goos: "darwin", result: "mac-test\n", wantHost: "mac-test", wantSystem: "Darwin"},
		{name: "linux", goos: "linux", result: "linux-test", wantHost: "linux-test", wantSystem: "Linux"},
		{name: "darwin lookup failure", goos: "darwin", lookupErr: failure, wantErr: true},
		{name: "linux lookup failure", goos: "linux", lookupErr: failure, wantErr: true},
		{name: "darwin blank", goos: "darwin", result: " \n", wantErr: true},
		{name: "linux blank", goos: "linux", result: " ", wantErr: true},
		{name: "unsupported", goos: "windows", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			darwinCalls, linuxCalls := 0, 0
			host, system, err := hostnameForOS(tc.goos,
				func() (string, error) { darwinCalls++; return tc.result, tc.lookupErr },
				func() (string, error) { linuxCalls++; return tc.result, tc.lookupErr },
			)
			if tc.goos == "darwin" && (darwinCalls != 1 || linuxCalls != 0) ||
				tc.goos == "linux" && (linuxCalls != 1 || darwinCalls != 0) ||
				tc.goos == "windows" && (darwinCalls != 0 || linuxCalls != 0) {
				t.Fatal("looked up the wrong hostname source")
			}
			if (err != nil) != tc.wantErr || host != tc.wantHost || system != tc.wantSystem {
				t.Fatal("unexpected hostname result", host, system, err)
			}
			if tc.lookupErr != nil && !errors.Is(err, tc.lookupErr) {
				t.Fatal("lookup failure was not propagated")
			}
		})
	}
}

func TestPersonalValidation(t *testing.T) {
	root := testRepo(t)
	data := fixture(t, root)
	if _, e := validatePersonal(root, data, false); e != nil {
		t.Fatal(e)
	}
	if _, e := validatePersonal(root, bytes.Replace(data, []byte("\"personal\""), []byte("\"example\""), 1), false); e == nil {
		t.Fatal("accepted CI example")
	}
	if _, e := validatePersonal(root, []byte("not json"), false); e == nil {
		t.Fatal("accepted malformed file")
	}
	var obj map[string]any
	_ = json.Unmarshal(data, &obj)
	obj["username"] = "different-user"
	obj["hostname"] = "different-host"
	wrong, _ := json.Marshal(obj)
	if _, e := validatePersonal(root, wrong, false); e == nil {
		t.Fatal("accepted incorrect user")
	}
	if _, e := validatePersonal(root, wrong, true); e != nil {
		t.Fatal("could not bind to new host", e)
	}
}
func TestPersonalSchemaVersion(t *testing.T) {
	root := testRepo(t)
	data := fixture(t, root)
	var obj map[string]any
	if e := json.Unmarshal(data, &obj); e != nil {
		t.Fatal(e)
	}
	delete(obj, "schemaVersion")
	legacy, _ := json.Marshal(obj)
	normalized, e := validatePersonal(root, legacy, false)
	if e != nil {
		t.Fatal("unversioned configuration not accepted", e)
	}
	if !bytes.Equal(normalized, data) {
		t.Fatal("legacy normalization differs from version 1 fixture")
	}
	for name, version := range map[string]any{
		"future": 2, "zero": 0, "negative": -1, "string": "1",
		"boolean": true, "null": nil, "fraction": 1.5,
	} {
		t.Run(name, func(t *testing.T) {
			obj["schemaVersion"] = version
			raw, _ := json.Marshal(obj)
			if _, e := validatePersonal(root, raw, false); e == nil {
				t.Fatal("unsupported schema version accepted")
			}
			if _, e := validatePersonal(root, raw, true); e == nil {
				t.Fatal("unsupported schema version accepted when rebinding")
			}
		})
	}
	decimal := bytes.Replace(data, []byte(`"schemaVersion": 1`), []byte(`"schemaVersion": 1.0`), 1)
	if _, e := validatePersonal(root, decimal, false); e == nil {
		t.Fatal("non-integer schema version accepted")
	}
}

func TestFirefoxConsent(t *testing.T) {
	root := testRepo(t)
	var obj map[string]any
	if e := json.Unmarshal(fixture(t, root), &obj); e != nil {
		t.Fatal(e)
	}
	for _, value := range []any{true, false} {
		obj["firefox"] = map[string]any{"skipTermsOfUse": value}
		raw, _ := json.Marshal(obj)
		if _, e := validatePersonal(root, raw, false); e != nil {
			t.Fatal(e)
		}
	}
	delete(obj, "firefox")
	raw, _ := json.Marshal(obj)
	if _, e := validatePersonal(root, raw, false); e != nil {
		t.Fatal(e)
	}
	for _, invalid := range []any{nil, true, map[string]any{}, map[string]any{"skipTermsOfUse": "true"}, map[string]any{"skipTermsOfUse": 1}, map[string]any{"skipTermsOfUse": true, "unexpected": true}} {
		obj["firefox"] = invalid
		raw, _ := json.Marshal(obj)
		if _, e := validatePersonal(root, raw, false); e == nil {
			t.Fatal("invalid Firefox consent accepted")
		}
	}
}

func makeKey(t *testing.T, root, path string) []string {
	t.Helper()
	args := []string{"-o", path}
	help, _ := exec.Command("age-keygen", "-help").CombinedOutput()
	if bytes.Contains(help, []byte("-pq=false")) {
		args = append([]string{"-pq=false"}, args...)
	}
	if _, e := capture(root, "age-keygen", nil, nil, args...); e != nil {
		t.Fatal(e)
	}
	keys, e := publicRecipients(root, path)
	if e != nil {
		t.Fatal(e)
	}
	return keys
}
func TestSOPSMultiRecipientRoundTrip(t *testing.T) {
	root := testRepo(t)
	dir := t.TempDir()
	machine := filepath.Join(dir, "machine.agekey")
	recovery := filepath.Join(dir, "recovery.agekey")
	wrong := filepath.Join(dir, "wrong.agekey")
	keys := makeKey(t, root, machine)
	keys = append(keys, makeKey(t, root, recovery)...)
	makeKey(t, root, wrong)
	t.Setenv("SOPS_AGE_KEY_FILE", machine)
	plain := fixture(t, root)
	cipher, e := encrypt(root, plain, keys)
	if e != nil {
		t.Fatal(e)
	}
	for _, str := range []string{"Fictional Private Name", "fake-private@example.invalid", "sshHosts", "homebrew", "publicSigningKey"} {
		if bytes.Contains(cipher, []byte(str)) {
			t.Fatal("plaintext leaked", str)
		}
	}
	got, e := decrypt(root, cipher)
	if e != nil || !bytes.Equal(got, plain) {
		t.Fatal("machine decrypt failed", e)
	}
	t.Setenv("SOPS_AGE_KEY_FILE", recovery)
	got, e = decrypt(root, cipher)
	if e != nil || !bytes.Equal(got, plain) {
		t.Fatal("recovery decrypt failed", e)
	}
	t.Setenv("SOPS_AGE_KEY_FILE", wrong)
	if _, e = decrypt(root, cipher); e == nil {
		t.Fatal("wrong key could decrypt")
	}
	if _, e = decrypt(root, plain); e == nil {
		t.Fatal("accepted plaintext")
	}
}
func TestBackupAndRestoreActions(t *testing.T) {
	source := testRepo(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if e := os.MkdirAll(filepath.Join(root, "scripts"), 0700); e != nil {
		t.Fatal(e)
	}
	var e error
	key := filepath.Join(dir, "key")
	makeKey(t, root, key)
	t.Setenv("SOPS_AGE_KEY_FILE", key)
	p := filepath.Join(dir, "personal.json")
	data := fixture(t, source)
	if e = os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("DOTFILES_PERSONAL_FILE", p)
	var out bytes.Buffer
	action := func(a, label, input string) error {
		return runAction(root, a, label, console{bufio.NewReader(strings.NewReader(input)), &out})
	}
	if e = action("encrypt", "", "\nworkstation\ny\n"); e != nil {
		t.Fatal(e)
	}
	dest := filepath.Join(root, "personal", "workstation.json.enc")
	cipher, e := os.ReadFile(dest)
	if e != nil {
		t.Fatal(e)
	}
	if e = action("encrypt", "", "\nworkstation\nn\n"); e == nil {
		t.Fatal("overwrite not cancelled")
	}
	after, _ := os.ReadFile(dest)
	if !bytes.Equal(cipher, after) {
		t.Fatal("cipher changed after denial")
	}
	if e = action("verify", "../workstation", ""); e == nil {
		t.Fatal("invalid selected backup accepted")
	}
	if e = action("restore", "missing", ""); e == nil {
		t.Fatal("missing selected backup accepted")
	}
	if e = action("verify", "workstation", ""); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(out.String(), "exactly matches") {
		t.Fatal("backup verification missing")
	}
	if e = os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e = action("restore", "workstation", "n\n"); e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(p)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal("restored file differs", e)
	}
	if e = action("restore", "workstation", "n\nn\n"); e == nil {
		t.Fatal("restore replaced without confirmation")
	}
	after, _ = os.ReadFile(p)
	if !bytes.Equal(got, after) {
		t.Fatal("local identity changed after denial")
	}

	// Simulate a backup made by the original unversioned manager.
	var obj map[string]any
	if e = json.Unmarshal(data, &obj); e != nil {
		t.Fatal(e)
	}
	delete(obj, "schemaVersion")
	legacy, _ := json.Marshal(obj)
	recipients, e := publicRecipients(root, key)
	if e != nil {
		t.Fatal(e)
	}
	oldCipher, e := encrypt(root, legacy, recipients)
	if e != nil {
		t.Fatal(e)
	}
	oldDest := filepath.Join(root, "personal", "legacy.json.enc")
	if e = os.WriteFile(oldDest, oldCipher, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e = action("restore", "legacy", "n\n"); e != nil {
		t.Fatal("legacy restore failed", e)
	}
	got, e = os.ReadFile(p)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal("legacy restore did not migrate to schema 1", e)
	}
	out.Reset()
	if e = action("verify", "legacy", ""); e != nil || !strings.Contains(out.String(), "after schema normalization") {
		t.Fatal("legacy backup did not verify against migrated file", e)
	}
	after, _ = os.ReadFile(oldDest)
	if !bytes.Equal(oldCipher, after) {
		t.Fatal("legacy backup was modified")
	}

	// A new backup from unversioned local data is versioned without replacing
	// the local file, and verification recognizes the same configuration.
	if e = os.WriteFile(p, legacy, 0600); e != nil {
		t.Fatal(e)
	}
	if e = action("encrypt", "", "\nversioned\ny\n"); e != nil {
		t.Fatal(e)
	}
	newCipher, e := os.ReadFile(filepath.Join(root, "personal", "versioned.json.enc"))
	if e != nil {
		t.Fatal(e)
	}
	got, e = decrypt(root, newCipher)
	if e != nil || !bytes.Equal(got, data) {
		t.Fatal("new backup is not schema version 1", e)
	}
	after, _ = os.ReadFile(p)
	if !bytes.Equal(legacy, after) {
		t.Fatal("encryption unexpectedly rewrote local file")
	}
	out.Reset()
	if e = action("verify", "versioned", ""); e != nil || !strings.Contains(out.String(), "after schema normalization") {
		t.Fatal("versioned backup did not verify against legacy local data", e)
	}

	// Future schema versions must never overwrite a local file or be backed up.
	obj["schemaVersion"] = 2
	future, _ := json.Marshal(obj)
	futureCipher, e := encrypt(root, future, recipients)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "personal", "future.json.enc"), futureCipher, 0600); e != nil {
		t.Fatal(e)
	}
	if e = action("restore", "future", "n\ny\n"); e == nil {
		t.Fatal("restored unsupported schema version")
	}
	after, _ = os.ReadFile(p)
	if !bytes.Equal(legacy, after) {
		t.Fatal("unsupported restore rewrote local file")
	}
	if e = os.WriteFile(p, future, 0600); e != nil {
		t.Fatal(e)
	}
	if e = action("encrypt", "", "\nunsupported\ny\n"); e == nil {
		t.Fatal("encrypted unsupported schema version")
	}
	if _, e = os.Stat(filepath.Join(root, "personal", "unsupported.json.enc")); !os.IsNotExist(e) {
		t.Fatal("unsupported backup written")
	}
}

func TestVerifyBackupValidatesBeforeComparing(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if e := os.MkdirAll(filepath.Join(root, "personal"), 0700); e != nil {
		t.Fatal(e)
	}
	key := filepath.Join(dir, "key")
	recipients := makeKey(t, root, key)
	t.Setenv("SOPS_AGE_KEY_FILE", key)
	local := filepath.Join(dir, "personal.json")
	t.Setenv("DOTFILES_PERSONAL_FILE", local)
	valid := fixture(t, testRepo(t))
	if !bytes.Contains(valid, []byte(`"schemaVersion": 1`)) {
		t.Fatal("expected current schema fixture")
	}
	future := bytes.Replace(valid, []byte(`"schemaVersion": 1`), []byte(`"schemaVersion": 2`), 1)
	duplicate := bytes.Replace(valid, []byte(`"schemaVersion": 1`), []byte(`"schemaVersion": 1, "schemaVersion": 1`), 1)
	different := bytes.Replace(valid, []byte("Fictional Private Name"), []byte("Another Fictional Name"), 1)
	malformed := []byte(`{"private": "fictional-invalid-value"`)
	for _, tc := range []struct {
		name          string
		backup, local []byte
		message       string
		fail          bool
	}{
		{"valid-missing", valid, nil, "passes personal configuration validation", false},
		{"valid-identical", valid, valid, "exactly matches", false},
		{"valid-different", valid, different, "differs from", false},
		{"valid-invalid-local", valid, malformed, "local configuration validation failed", true},
		{"future-missing", future, nil, "backup validation failed", true},
		{"future-identical", future, future, "backup validation failed", true},
		{"future-different", future, valid, "backup validation failed", true},
		{"duplicate-identical", duplicate, duplicate, "backup validation failed", true},
		{"malformed-missing", malformed, nil, "backup validation failed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if e := os.Remove(local); e != nil && !os.IsNotExist(e) {
				t.Fatal(e)
			}
			if tc.local != nil {
				if e := os.WriteFile(local, tc.local, 0600); e != nil {
					t.Fatal(e)
				}
			}
			cipher, e := encrypt(root, tc.backup, recipients)
			if e != nil {
				t.Fatal(e)
			}
			dest := filepath.Join(root, "personal", "fixture.json.enc")
			if e = os.WriteFile(dest, cipher, 0600); e != nil {
				t.Fatal(e)
			}
			var out bytes.Buffer
			e = runAction(root, "verify", "fixture", console{bufio.NewReader(strings.NewReader("")), &out})
			result := out.String()
			if tc.fail {
				if e == nil || result != "" {
					t.Fatal("verification reported success for invalid configuration")
				}
				result = e.Error()
			} else if e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(result, tc.message) {
				t.Fatal("unexpected verification result")
			}
			for _, private := range []string{"Fictional Private Name", "fake-private@example.invalid", "Another Fictional Name", "fictional-invalid-value"} {
				if strings.Contains(result, private) {
					t.Fatal("verification exposed a private value")
				}
			}
			after, e := os.ReadFile(dest)
			if e != nil || !bytes.Equal(cipher, after) {
				t.Fatal("verification changed the encrypted file")
			}
			after, e = os.ReadFile(local)
			if tc.local == nil {
				if !os.IsNotExist(e) {
					t.Fatal("verification created a local file")
				}
			} else if e != nil || !bytes.Equal(tc.local, after) {
				t.Fatal("verification changed the local file")
			}
		})
	}
}

func TestFirefoxAddonBackupRoundTrip(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if e := os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	key := filepath.Join(dir, "key")
	makeKey(t, root, key)
	t.Setenv("SOPS_AGE_KEY_FILE", key)
	local := filepath.Join(dir, "config", "personal.json")
	t.Setenv("DOTFILES_PERSONAL_FILE", local)
	sb := filepath.Join(dir, "sponsorblock.json")
	da := filepath.Join(dir, "dearrow.json")
	data := filepath.Join(dir, "other.json")
	ub := filepath.Join(dir, "ublock.json")
	rgh := filepath.Join(dir, "refined-github.json")
	exports := map[string][]byte{sb: []byte("{\"userID\":\"fictional-private-identifier-1\"}\n"), da: []byte("{\"userID\":\"fictional-private-identifier-2\"}\n"), data: []byte("{\"segments\":[]}\n"), ub: []byte(`{"userSettings":{},"selectedFilterLists":["ublock-filters"],"userFilters":["fictional-private.example.invalid"]}`), rgh: []byte(`{"__webextOptionsSync":"Refined GitHub","personalToken":["fictional-private-token"],"feature:example":false}`)}
	for p, v := range exports {
		if e := os.WriteFile(p, v, 0600); e != nil {
			t.Fatal(e)
		}
	}
	var out bytes.Buffer
	action := func(a, input string) error {
		return runAction(root, a, "", console{bufio.NewReader(strings.NewReader(input)), &out})
	}
	recovery := makeKey(t, root, filepath.Join(dir, "recovery-key"))
	input := strings.Join([]string{sb, data, da, "", ub, rgh, strings.Join(recovery, ","), "y", ""}, "\n")
	if e := action("firefox-backup", input); e != nil {
		t.Fatal(e)
	}
	dest, e := firefoxBackupPath(root)
	if e != nil {
		t.Fatal(e)
	}
	cipher, e := os.ReadFile(dest)
	if e != nil {
		t.Fatal(e)
	}
	if e = validateEnvelope(cipher); e != nil || bytes.Contains(cipher, []byte("fictional-private-identifier")) {
		t.Fatal("not a sealed backup", e)
	}
	if labels, e := listBackups(root); e != nil || len(labels) != 0 {
		t.Fatal("browser backup mixed with identity backups", e)
	}
	if e = action("firefox-restore", "y\n"); e != nil {
		t.Fatal(e)
	}
	folders, e := filepath.Glob(filepath.Join(filepath.Dir(local), "firefox-addon-restore-*"))
	if e != nil || len(folders) != 1 {
		t.Fatal("missing private restore directory", e)
	}
	for name, src := range map[string]string{"sponsorblock-options.json": sb, "sponsorblock-data.json": data, "dearrow-options.json": da, ublockExport: ub, "refined-github-options.json": rgh} {
		p := filepath.Join(folders[0], name)
		got, e := os.ReadFile(p)
		if e != nil || !bytes.Equal(got, exports[src]) {
			t.Fatal("restore did not preserve original bytes", e)
		}
		st, e := os.Stat(p)
		if e != nil || st.Mode().Perm() != 0600 {
			t.Fatal("restored file is not owner-only", e)
		}
	}
	if _, e = os.Stat(filepath.Join(folders[0], "dearrow-data.json")); !os.IsNotExist(e) {
		t.Fatal("unexpected optional export")
	}
	if e = action("firefox-backup", strings.Join([]string{sb, "", da, "", "", "", strings.Join(recovery, ","), "n", ""}, "\n")); e == nil {
		t.Fatal("overwrote backup without confirmation")
	}
	after, e := os.ReadFile(dest)
	if e != nil || !bytes.Equal(cipher, after) {
		t.Fatal("backup changed unexpectedly", e)
	}
	// An omitted recovery recipient may not silently lose access.
	if e = action("firefox-backup", strings.Join([]string{sb, "", da, "", "", "", "", "n", ""}, "\n")); e == nil {
		t.Fatal("removed a recovery recipient without confirmation")
	}
	if unchanged, e := os.ReadFile(dest); e != nil || !bytes.Equal(cipher, unchanged) {
		t.Fatal("backup changed despite declined recovery recipient removal", e)
	}
	// Re-running without optional exports must retain the previously encrypted bytes.
	if e = action("firefox-backup", strings.Join([]string{sb, "", da, "", "", "", strings.Join(recovery, ","), "y", ""}, "\n")); e != nil {
		t.Fatal(e)
	}
	updated, e := os.ReadFile(dest)
	if e != nil {
		t.Fatal(e)
	}
	plain, e := decrypt(root, updated)
	if e != nil {
		t.Fatal(e)
	}
	var preserved addonBackup
	if e = json.Unmarshal(plain, &preserved); e != nil || !bytes.Equal(preserved.Exports["refined-github-options.json"], exports[rgh]) || !bytes.Equal(preserved.Exports[ublockExport], exports[ub]) || !bytes.Equal(preserved.Exports["sponsorblock-data.json"], exports[data]) {
		t.Fatal("previous optional exports were lost")
	}
	t.Setenv("SOPS_AGE_KEY_FILE", filepath.Join(dir, "recovery-key"))
	if got, e := decrypt(root, updated); e != nil || !bytes.Equal(got, plain) {
		t.Fatal("recovery recipient was lost", e)
	}
	t.Setenv("SOPS_AGE_KEY_FILE", key)
	if strings.Contains(out.String(), "fictional-private-token") || bytes.Contains(updated, []byte("fictional-private-token")) {
		t.Fatal("private token appeared in output or ciphertext")
	}
	if _, e = readAddonExport(root, dest); e == nil {
		t.Fatal("accepted input inside checkout")
	}
	if e = os.Chmod(sb, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = readAddonExport(root, sb); e == nil {
		t.Fatal("accepted non-private export")
	}
	if e = validateAddonBackup(addonBackup{Version: 1, Exports: map[string][]byte{"sponsorblock-options.json": exports[sb], "dearrow-options.json": exports[da], "../escape.json": []byte("{}")}}); e == nil {
		t.Fatal("accepted unexpected path")
	}
}

func TestUblockExportValidation(t *testing.T) {
	for _, raw := range []string{
		`{"userSettings":{},"selectedFilterLists":["ublock-filters"],"userFilters":["fictional-private.example.invalid"]}`,
		`{"userSettings":{},"selectedFilterLists":[],"userFilters":"fictional-private.example.invalid"}`,
	} {
		if e := validateUblockExport([]byte(raw)); e != nil {
			t.Fatal("valid uBlock backup rejected", e)
		}
	}
	for _, raw := range []string{`{}`, `null`, `{"userSettings":null,"selectedFilterLists":[]}`, `{"userSettings":{},"selectedFilterLists":"invalid"}`} {
		if e := validateUblockExport([]byte(raw)); e == nil {
			t.Fatal("invalid uBlock backup accepted")
		}
	}
	// Backups created before uBlock support remain restorable.
	b := addonBackup{Version: 1, Exports: map[string][]byte{"sponsorblock-options.json": []byte("{}"), "dearrow-options.json": []byte("{}")}}
	if e := validateAddonBackup(b); e != nil {
		t.Fatal("old add-on backup rejected", e)
	}
	if e := firefoxBackupAction("", "unexpected", console{}); e == nil {
		t.Fatal("unknown action accepted")
	}
}

func TestRefinedGitHubExportValidation(t *testing.T) {
	for _, tc := range []struct {
		raw       string
		wantValid bool
	}{
		{`{"__webextOptionsSync":"Refined GitHub","personalToken":["fictional-private-token"],"feature:example":false}`, true},
		{`{"__webextOptionsSync":"Refined GitHub","personalToken":"fictional-legacy-token"}`, true},
		{`{"__webextOptionsSync":"Refined GitHub"}`, true},
		{`{}`, false},
		{`{"__webextOptionsSync":"Other extension"}`, false},
		{`{"__webextOptionsSync":null}`, false},
	} {
		b := addonBackup{Version: 1, Exports: map[string][]byte{"sponsorblock-options.json": []byte("{}"), "dearrow-options.json": []byte("{}"), "refined-github-options.json": []byte(tc.raw)}}
		if valid := validateAddonBackup(b) == nil; valid != tc.wantValid {
			t.Fatal("unexpected Refined GitHub export validation result")
		}
	}
}

func TestFirefoxIncrementalBackup(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "key")
	makeKey(t, root, key)
	t.Setenv("SOPS_AGE_KEY_FILE", key)
	recovery := makeKey(t, root, filepath.Join(dir, "recovery-key"))
	sb, da, data, refined := filepath.Join(dir, "sb.json"), filepath.Join(dir, "da.json"), filepath.Join(dir, "data.json"), filepath.Join(dir, "refined.json")
	for _, p := range []string{sb, da, data} {
		if err := os.WriteFile(p, []byte(`{"fixture":true}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw := []byte(`{"__webextOptionsSync":"Refined GitHub","personalToken":["fictional-private-token"]}`)
	if err := os.WriteFile(refined, raw, 0644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	action := func(a, input string) error {
		return runAction(root, a, "", console{bufio.NewReader(strings.NewReader(input)), &out})
	}
	if err := action("firefox-update", "6\n"+refined+"\ny\n"); err == nil {
		t.Fatal("update without existing backup accepted")
	}
	if err := action("firefox-backup", strings.Join([]string{sb, data, da, "", "", "", strings.Join(recovery, ","), "y", ""}, "\n")); err != nil {
		t.Fatal(err)
	}
	dest, err := firefoxBackupPath(root)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := action("firefox-update", "6\n"+refined+"\nn\n"); err == nil {
		t.Fatal("cancelled update succeeded")
	}
	after, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("cancelled update changed ciphertext", err)
	}
	if st, err := os.Stat(refined); err != nil || st.Mode().Perm() != 0644 {
		t.Fatal("cancelled update changed export permissions", err)
	}
	if err := action("firefox-update", "6\n"+refined+"\ny\n"); err != nil {
		t.Fatal(err)
	}
	final, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := decrypt(root, final)
	if err != nil {
		t.Fatal(err)
	}
	var b addonBackup
	if err = json.Unmarshal(plain, &b); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sponsorblock-options.json", "sponsorblock-data.json", "dearrow-options.json"} {
		if !bytes.Equal(b.Exports[name], []byte(`{"fixture":true}`)) {
			t.Fatal("existing export changed", name)
		}
	}
	if !bytes.Equal(b.Exports[refinedGitHubExport], raw) {
		t.Fatal("Refined GitHub export missing")
	}
	if st, err := os.Stat(refined); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("export is not owner-only", err)
	}
	// Invalid native JSON must not overwrite the valid encrypted backup.
	invalid := filepath.Join(dir, "invalid.json")
	if err := os.WriteFile(invalid, []byte(`{"__webextOptionsSync":"wrong extension"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := action("firefox-update", "6\n"+invalid+"\ny\n"); err == nil {
		t.Fatal("wrong extension accepted")
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, final) {
		t.Fatal("invalid export replaced backup", err)
	}
	// Refresh SponsorBlock options without touching its local data or DeArrow.
	fresh := []byte(`{"fixture":false}`)
	if err := os.WriteFile(sb, fresh, 0600); err != nil {
		t.Fatal(err)
	}
	if err := action("firefox-update", "1\n"+sb+"\ny\n"); err != nil {
		t.Fatal(err)
	}
	final, err = os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	plain, err = decrypt(root, final)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(plain, &b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.Exports["sponsorblock-options.json"], fresh) || !bytes.Equal(b.Exports["sponsorblock-data.json"], []byte(`{"fixture":true}`)) || !bytes.Equal(b.Exports["dearrow-options.json"], []byte(`{"fixture":true}`)) || !bytes.Equal(b.Exports[refinedGitHubExport], raw) {
		t.Fatal("incremental SponsorBlock update did not preserve unrelated exports")
	}
	t.Setenv("SOPS_AGE_KEY_FILE", filepath.Join(dir, "recovery-key"))
	if got, err := decrypt(root, final); err != nil || !bytes.Equal(got, plain) {
		t.Fatal("recovery recipient lost", err)
	}
	if strings.Contains(out.String(), "fictional-private-token") || bytes.Contains(final, []byte("fictional-private-token")) {
		t.Fatal("private export leaked")
	}
}

func TestGuidedFirefoxBackup(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "key")
	makeKey(t, root, key)
	t.Setenv("SOPS_AGE_KEY_FILE", key)
	folder := filepath.Join(dir, "exports")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{"SponsorBlockConfig_2027-01-02_14.00.00.json": `{"fixture":"sb"}`, "SponsorBlockOtherData_2027-01-02_14.00.00.json": `{"fixture":"local"}`, "DeArrowConfig_2027-01-02_14.00.00.json": `{"fixture":"da"}`, "Refined GitHub options.json": `{"__webextOptionsSync":"Refined GitHub","personalToken":["fictional-private-token"]}`}
	for name, data := range fixtures {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	action := func(input string) error {
		return runAction(root, "firefox-guided-backup", "", console{bufio.NewReader(strings.NewReader(input)), &out})
	}
	if err := action(folder + "\ny\n\ny\n"); err != nil {
		t.Fatal(err)
	}
	dest, err := firefoxBackupPath(root)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := decrypt(root, original)
	if err != nil {
		t.Fatal(err)
	}
	var b addonBackup
	if err = json.Unmarshal(plain, &b); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"sponsorblock-options.json": "SponsorBlockConfig_2027-01-02_14.00.00.json", "sponsorblock-data.json": "SponsorBlockOtherData_2027-01-02_14.00.00.json", "dearrow-options.json": "DeArrowConfig_2027-01-02_14.00.00.json", refinedGitHubExport: "Refined GitHub options.json"} {
		if string(b.Exports[name]) != fixtures[src] {
			t.Fatalf("missing export %s", name)
		}
		st, err := os.Stat(filepath.Join(folder, src))
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("download not secured", err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "SponsorBlockConfig_2027-01-02_15.00.00.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := action(folder + "\ny\ny\n"); err == nil {
		t.Fatal("ambiguous exports accepted")
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, original) {
		t.Fatal("ambiguous exports changed backup", err)
	}
	// Updating from a second dedicated folder must preserve other exports.
	second := filepath.Join(dir, "next-exports")
	if err = os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	next := []byte(`{"__webextOptionsSync":"Refined GitHub","feature:example":false}`)
	if err = os.WriteFile(filepath.Join(second, "Refined GitHub options.json"), next, 0644); err != nil {
		t.Fatal(err)
	}
	if err = action(second + "\ny\ny\n"); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	plain, err = decrypt(root, saved)
	if err != nil {
		t.Fatal(err)
	}
	var updated addonBackup
	if err = json.Unmarshal(plain, &updated); err != nil {
		t.Fatal(err)
	}
	for name, value := range b.Exports {
		if name != refinedGitHubExport && !bytes.Equal(value, updated.Exports[name]) {
			t.Fatal("unselected export changed", name)
		}
	}
	if !bytes.Equal(updated.Exports[refinedGitHubExport], next) {
		t.Fatal("new options not saved")
	}
	if strings.Contains(out.String(), "fictional-private-token") {
		t.Fatal("token leaked")
	}
	// Default creation must provide a fresh owner-only directory outside Git.
	t.Setenv("DOTFILES_PERSONAL_FILE", filepath.Join(dir, "personal", "personal.json"))
	fresh, err := guidedExportFolder(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(fresh); err != nil || st.Mode().Perm() != 0700 || inside(root, fresh) {
		t.Fatal("default export folder not private", err)
	}
}
