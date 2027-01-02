package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
	term "github.com/charmbracelet/x/term"
)

func terminal(root, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = root
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Interactive activation must keep the original preview/cleanup confirmation.
	cmd.Env = withoutEnv(os.Environ(), "DOTFILES_CONFIRM_ZAP", "DOTFILES_CONFIRM_SETAPP_CLEANUP", "DOTFILES_CONFIRM_VSCODE_CLEANUP")
	return cmd.Run()
}
func showBackups(root string, c console) error {
	names, e := listBackups(root)
	if e != nil {
		return e
	}
	if len(names) == 0 {
		fmt.Fprintln(c.out, "No encrypted backups found.")
	} else {
		fmt.Fprintln(c.out, "Encrypted backup labels:", strings.Join(names, ", "))
	}
	return nil
}
func promptBackupLabel(root string, c console) (string, error) {
	if e := showBackups(root, c); e != nil {
		return "", e
	}
	name, e := c.ask("Neutral backup label (not a username or hostname): ")
	if e != nil {
		return "", e
	}
	return backupPath(root, name)
}
func installPersonal(root string, data []byte, c console) error {
	p, e := personalPath(root)
	if e != nil {
		return e
	}
	old, e := readPrivate(root, p)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if exists && !c.confirm("Replace the current local personal configuration?") {
		return errors.New("cancelled")
	}
	if e = atomicWrite(p, data, old, exists); e != nil {
		return e
	}
	fmt.Fprintln(c.out, "Local personal configuration saved. No system activation performed. Run Preview before switching.")
	return nil
}
func runAction(root, a, selectedBackup string, c console) error {
	return runActionMode(root, a, selectedBackup, c, true)
}

func runActionMode(root, a, selectedBackup string, c console, menu bool) error {
	if isSystemAction(a) {
		return systemAction(root, a, c, menu)
	}
	switch a {
	case "firefox-backup", "firefox-update", "firefox-guided-backup", "firefox-restore":
		return firefoxBackupAction(root, a, c)
	case "machines":
		_, host, system, e := localIdentity(root)
		if e != nil {
			return e
		}
		fmt.Fprintf(c.out, "Local machine: %s (%s/%s)\n", host, system, runtime.GOARCH)
		p, e := personalPath(root)
		if e != nil {
			return e
		}
		if _, e = os.Stat(p); e == nil {
			fmt.Fprintln(c.out, "Local personal configuration: present")
		} else if os.IsNotExist(e) {
			fmt.Fprintln(c.out, "Local personal configuration: missing")
		} else {
			return e
		}
		fmt.Fprintln(c.out, "A backup label is not a deployable NixOS host. NixOS hardware configuration remains in a separate host flake.")
		return showBackups(root, c)
	case "key-status":
		p, e := keyPath(root)
		if e != nil {
			return e
		}
		if _, e = os.Stat(p); os.IsNotExist(e) {
			fmt.Fprintln(c.out, "No local age key. Generate or import one first.")
			return nil
		}
		keys, e := publicRecipients(root, p)
		if e != nil {
			return e
		}
		fmt.Fprintf(c.out, "Local public recipient(s): %s\n", strings.Join(keys, ", "))
		return nil
	case "key-generate":
		p, e := keyPath(root)
		if e != nil {
			return e
		}
		if _, e = os.Lstat(p); !os.IsNotExist(e) {
			return errors.New("key already exists or cannot be inspected; it will not be replaced")
		}
		if !c.confirm("Generate a local age identity outside Git? Keep a secure offline recovery copy.") {
			return errors.New("cancelled")
		}
		if e = os.MkdirAll(filepath.Dir(p), 0700); e != nil {
			return e
		}
		// age-keygen itself creates the key securely with exclusive creation.
		args := []string{"-o", p}
		help, _ := exec.Command("age-keygen", "-help").CombinedOutput()
		if bytes.Contains(help, []byte("-pq=false")) {
			args = append([]string{"-pq=false"}, args...)
		}
		if _, e = capture(root, "age-keygen", nil, nil, args...); e != nil {
			return e
		}
		keys, e := publicRecipients(root, p)
		if e != nil {
			return e
		}
		fmt.Fprintf(c.out, "Created key file at %s\nPublic recipient: %s\nStore a private recovery copy outside Git.\n", p, strings.Join(keys, ", "))
		return nil
	case "key-import":
		p, e := keyPath(root)
		if e != nil {
			return e
		}
		if _, e = os.Lstat(p); !os.IsNotExist(e) {
			return errors.New("destination already exists; existing key never overwritten")
		}
		raw, e := c.ask("Path to an owner-only age key file (or Enter to paste one key privately): ")
		if e != nil {
			return e
		}
		var keys []string
		var data []byte
		if raw == "" {
			if !term.IsTerminal(os.Stdin.Fd()) {
				return errors.New("private paste requires an interactive terminal")
			}
			fmt.Fprint(c.out, "Paste one AGE-SECRET-KEY line (input hidden): ")
			data, e = term.ReadPassword(os.Stdin.Fd())
			fmt.Fprintln(c.out)
			if e != nil {
				return errors.New("key input cancelled")
			}
			data = append(bytes.TrimSpace(data), '\n')
			if !bytes.HasPrefix(data, []byte("AGE-SECRET-KEY-")) || bytes.Count(data, []byte("\n")) != 1 {
				return errors.New("expected a single age private key line")
			}
			public, err := capture(root, "age-keygen", nil, data, "-y")
			if err != nil {
				return err
			}
			keys, e = recipients(strings.Join(strings.Fields(string(public)), ","))
		} else {
			if strings.HasPrefix(raw, "~/") {
				h, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				raw = filepath.Join(h, raw[2:])
			}
			source, err := privatePath(root, raw)
			if err != nil {
				return err
			}
			keys, e = publicRecipients(root, source)
			if e != nil {
				return e
			}
			data, e = readPrivate(root, source)
		}
		if e != nil {
			return e
		}
		fmt.Fprintln(c.out, "Public recipient(s):", strings.Join(keys, ", "))
		if !c.confirm("Import this key locally (no existing key will be replaced)?") {
			return errors.New("cancelled")
		}
		return atomicWrite(p, data, nil, false)
	case "encrypt":
		p, e := personalPath(root)
		if e != nil {
			return e
		}
		data, e := readPrivate(root, p)
		if e != nil {
			return e
		}
		// Encrypt the validated, versioned representation; do not rewrite the local file.
		data, e = validatePersonal(root, data, false)
		if e != nil {
			return e
		}
		kp, e := keyPath(root)
		if e != nil {
			return e
		}
		keys, e := publicRecipients(root, kp)
		if e != nil {
			return e
		}
		fmt.Fprintln(c.out, "Local public recipient(s):", strings.Join(keys, ", "))
		extra, e := c.ask("Additional recovery/device public recipients (comma-separated, or Enter): ")
		if e != nil {
			return e
		}
		if extra != "" {
			keys, e = recipients(strings.Join(keys, ",") + "," + extra)
			if e != nil {
				return e
			}
		}
		fmt.Fprintln(c.out, "Recipients for this backup:", strings.Join(keys, ", "))
		dest, e := promptBackupLabel(root, c)
		if e != nil {
			return e
		}
		old, e := os.ReadFile(dest)
		exists := e == nil
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if exists {
			if e = validateEnvelope(old); e != nil {
				return errors.New("refusing to overwrite an unrecognized backup")
			}
			if !c.confirm("Replace encrypted backup with these recipients? Previously published copies remain decryptable by old recipients.") {
				return errors.New("cancelled")
			}
		} else if !c.confirm("Create encrypted backup? Review Git status before committing; the label and public recipients will be visible.") {
			return errors.New("cancelled")
		}
		encrypted, e := encrypt(root, data, keys)
		if e != nil {
			return e
		}
		roundtrip, e := decrypt(root, encrypted)
		if e != nil || !bytes.Equal(data, roundtrip) {
			return errors.New("encryption round-trip failed; no backup written")
		}
		if e = atomicWrite(dest, encrypted, old, exists); e != nil {
			return e
		}
		fmt.Fprintln(c.out, "Encrypted backup saved and round-trip verified. No Git commit or push performed.")
		return nil
	case "verify", "restore":
		path, e := backupPath(root, selectedBackup)
		if e != nil {
			return e
		}
		encrypted, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		data, e := decrypt(root, encrypted)
		if e != nil {
			return e
		}
		if a == "verify" {
			// A decryptable backup is not necessarily a recoverable configuration.
			// Validate before inspecting the local file, even if it is missing or
			// byte-for-byte identical. The validator never includes private values.
			backupNormal, e := validatePersonal(root, data, false)
			if e != nil {
				return fmt.Errorf("backup validation failed: %w", e)
			}
			p, e := personalPath(root)
			if e != nil {
				return e
			}
			local, e := readPrivate(root, p)
			if os.IsNotExist(e) {
				fmt.Fprintln(c.out, "Backup decrypts and passes personal configuration validation; local identity is missing.")
				return nil
			}
			if e != nil {
				return e
			}
			if bytes.Equal(local, data) {
				fmt.Fprintln(c.out, "Backup decrypts and exactly matches the local personal configuration.")
			} else {
				// Legacy files can be equivalent after adding schemaVersion and
				// canonicalizing JSON, without rewriting either input.
				localNormal, e := validatePersonal(root, local, false)
				if e != nil {
					return fmt.Errorf("local configuration validation failed: %w", e)
				}
				if bytes.Equal(localNormal, backupNormal) {
					fmt.Fprintln(c.out, "Backup decrypts and matches the local personal configuration after schema normalization.")
				} else {
					fmt.Fprintln(c.out, "Backup decrypts, but differs from the current local configuration.")
				}
			}
			return nil
		}
		rebind := c.confirm("Bind the restored username/hostname to this machine? Other settings and app inventory remain unchanged.")
		normalized, e := validatePersonal(root, data, rebind)
		if e != nil {
			return e
		}
		return installPersonal(root, normalized, c)
	case "init":
		return initPersonal(root, c)
	case "edit":
		p, e := personalPath(root)
		if e != nil {
			return e
		}
		data, e := readPrivate(root, p)
		if e != nil {
			return e
		}
		tmp, e := os.MkdirTemp("", "dotfiles-edit-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		if inside(root, tmp) {
			return errors.New("temporary directory must be outside the checkout")
		}
		draft := filepath.Join(tmp, "personal.json")
		if e = os.WriteFile(draft, data, 0600); e != nil {
			return e
		}
		// Avoid swap, undo files, history and user plugins recording personal content.
		if e = terminal(root, "nvim", "-u", "NONE", "-i", "NONE", "-n", "-c", "set nobackup nowritebackup noundofile", draft); e != nil {
			return e
		}
		edited, e := readPrivate(root, draft)
		if e != nil {
			return e
		}
		if bytes.Equal(data, edited) {
			return nil
		}
		normalized, e := validatePersonal(root, edited, false)
		if e != nil {
			return e
		}
		if !c.confirm("Save validated local changes? Remember to refresh the encrypted backup.") {
			return errors.New("cancelled")
		}
		return atomicWrite(p, normalized, data, true)
	case "apps":
		p, e := personalPath(root)
		if e != nil {
			return e
		}
		data, e := readPrivate(root, p)
		if e != nil {
			return e
		}
		// Parse only the app inventory, not Git or SSH values.
		var obj struct {
			Homebrew struct {
				Casks      []string
				SetappApps []string
				MasApps    map[string]int
			}
		}
		if e = json.Unmarshal(data, &obj); e != nil {
			return errors.New("invalid local JSON")
		}
		for _, row := range []struct {
			name string
			apps []string
		}{{"Homebrew casks", obj.Homebrew.Casks}, {"Setapp apps", obj.Homebrew.SetappApps}} {
			fmt.Fprintf(c.out, "\n%s\n", presentation.Heading(c.out, fmt.Sprintf("%s (%d)", row.name, len(row.apps))))
			for _, name := range row.apps {
				fmt.Fprintf(c.out, "  %q\n", name)
			}
		}
		names := make([]string, 0, len(obj.Homebrew.MasApps))
		for k := range obj.Homebrew.MasApps {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Fprintf(c.out, "\n%s\n", presentation.Heading(c.out, fmt.Sprintf("App Store (%d)", len(names))))
		for _, k := range names {
			fmt.Fprintf(c.out, "  %q: %d\n", k, obj.Homebrew.MasApps[k])
		}
		return nil
	}
	return errors.New("unknown action")
}
