package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxAddonExport = 16 << 20
const ublockExport = "ublock-settings.json"

var addonExports = []struct {
	name, title string
	required    bool
}{
	{"sponsorblock-options.json", "SponsorBlock All Options", true},
	{"sponsorblock-data.json", "SponsorBlock All Other Data", false},
	{"dearrow-options.json", "DeArrow All Options", true},
	{"dearrow-data.json", "DeArrow All Other Data", false},
	{ublockExport, "uBlock Origin Back up to file", false},
}

type addonBackup struct {
	Version int               `json:"schemaVersion"`
	Exports map[string][]byte `json:"exports"`
}

// Keep browser credentials outside personal.json and the Nix store. Only this
// whole-file encrypted envelope can be tracked in the separate directory.
func firefoxBackupPath(root string) (string, error) {
	if _, e := backupPath(root, "check"); e != nil {
		return "", e
	}
	root, e := resolved(root)
	if e != nil {
		return "", e
	}
	dir := filepath.Join(root, "personal", "firefox")
	got, e := resolved(dir)
	if e != nil || got != dir {
		return "", errors.New("Firefox backup directory must not be a symlink")
	}
	if st, e := os.Lstat(dir); e == nil && !st.IsDir() {
		return "", errors.New("Firefox backup directory is not a directory")
	} else if e != nil && !os.IsNotExist(e) {
		return "", e
	}
	p := filepath.Join(dir, "addons.json.enc")
	if st, e := os.Lstat(p); e == nil && !st.Mode().IsRegular() {
		return "", errors.New("Firefox backup must be a regular file")
	} else if e != nil && !os.IsNotExist(e) {
		return "", e
	}
	return p, nil
}

func validateAddonBackup(b addonBackup) error {
	if b.Version != 1 {
		return errors.New("unsupported Firefox backup schema")
	}
	allowed := map[string]bool{}
	for _, x := range addonExports {
		allowed[x.name] = true
		raw, ok := b.Exports[x.name]
		if !ok {
			if x.required {
				return errors.New("missing required add-on options export")
			}
			continue
		}
		var obj map[string]json.RawMessage
		if len(raw) > maxAddonExport || json.Unmarshal(raw, &obj) != nil || obj == nil {
			return errors.New("expected a JSON object in each add-on export (maximum 16 MiB)")
		}
		if x.name == ublockExport {
			if e := validateUblockExport(raw); e != nil {
				return e
			}
		}
	}
	for name := range b.Exports {
		if !allowed[name] {
			return errors.New("unexpected Firefox export name")
		}
	}
	return nil
}

func readAddonExport(root, path string) ([]byte, error) {
	if strings.HasPrefix(path, "~/") {
		home, e := os.UserHomeDir()
		if e != nil {
			return nil, e
		}
		path = filepath.Join(home, path[2:])
	}
	p, e := privatePath(root, path)
	if e != nil {
		return nil, errors.New("export must be a regular owner-only file outside Git; use chmod 600 on the exported file")
	}
	st, e := os.Stat(p)
	if e != nil {
		return nil, e
	}
	if st.Size() > maxAddonExport {
		return nil, errors.New("add-on export exceeds 16 MiB")
	}
	return readPrivate(root, p)
}

// The public uBlock filter lists are configured through the Firefox policy;
// preserve an optional original export for private rules and manual recovery.
func validateUblockExport(raw []byte) error {
	var backup struct {
		UserSettings        map[string]json.RawMessage `json:"userSettings"`
		SelectedFilterLists []string                   `json:"selectedFilterLists"`
	}
	if len(raw) > maxAddonExport || json.Unmarshal(raw, &backup) != nil ||
		backup.UserSettings == nil || backup.SelectedFilterLists == nil {
		return errors.New("expected a uBlock Origin Settings backup from Back up to file")
	}
	return nil
}

func firefoxBackupAction(root, action string, c console) error {
	if action != "firefox-backup" && action != "firefox-restore" {
		return errors.New("unknown Firefox backup action")
	}
	dest, e := firefoxBackupPath(root)
	if e != nil {
		return e
	}
	if action == "firefox-backup" {
		b := addonBackup{Version: 1, Exports: map[string][]byte{}}
		fmt.Fprintln(c.out, "Export SponsorBlock and DeArrow options using Save to file, and optionally uBlock Origin using Settings → Back up to file, outside Git. Set each export to mode 600 (chmod 600). Do not paste private IDs into this terminal.")
		for _, x := range addonExports {
			suffix := " (Enter to skip)"
			if x.required {
				suffix = " (required)"
			}
			path, e := c.ask(x.title + " file path" + suffix + ": ")
			if e != nil {
				return e
			}
			if path == "" && !x.required {
				continue
			}
			if path == "" {
				return errors.New("cancelled: both options exports required")
			}
			data, e := readAddonExport(root, path)
			if e != nil {
				return e
			}
			b.Exports[x.name] = data
		}
		if e = validateAddonBackup(b); e != nil {
			return e
		}
		plain, e := json.Marshal(b)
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
		fmt.Fprintln(c.out, "Local public recipients:", strings.Join(keys, ", "))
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
		old, e := os.ReadFile(dest)
		exists := e == nil
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if exists {
			if e = validateEnvelope(old); e != nil {
				return errors.New("refusing to overwrite an unrecognized backup")
			}
		}
		if !c.confirm("Save this encrypted Firefox add-on backup? Existing ciphertext will be replaced; original exports are not modified.") {
			return errors.New("cancelled")
		}
		cipher, e := encrypt(root, plain, keys)
		if e != nil {
			return e
		}
		roundtrip, e := decrypt(root, cipher)
		if e != nil || !bytes.Equal(plain, roundtrip) {
			return errors.New("encryption round-trip failed; no backup written")
		}
		if e = atomicWrite(dest, cipher, old, exists); e != nil {
			return e
		}
		fmt.Fprintln(c.out, "Encrypted Firefox add-on backup saved and verified. Only personal/firefox/addons.json.enc should be committed; no push performed.")
		return nil
	}
	cipher, e := os.ReadFile(dest)
	if e != nil {
		return e
	}
	plain, e := decrypt(root, cipher)
	if e != nil {
		return e
	}
	var b addonBackup
	if json.Unmarshal(plain, &b) != nil {
		return errors.New("invalid Firefox backup")
	}
	if e = validateAddonBackup(b); e != nil {
		return e
	}
	if !c.confirm("Restore exports to a fresh owner-only folder outside Git? No browser profile will be modified.") {
		return errors.New("cancelled")
	}
	personal, e := personalPath(root)
	if e != nil {
		return e
	}
	parent := filepath.Dir(personal)
	if e = os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	out, e := os.MkdirTemp(parent, "firefox-addon-restore-")
	if e != nil {
		return e
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(out)
		}
	}()
	for _, x := range addonExports {
		if data, ok := b.Exports[x.name]; ok {
			if e = atomicWrite(filepath.Join(out, x.name), data, nil, false); e != nil {
				return e
			}
		}
	}
	success = true
	fmt.Fprintln(c.out, "Exports restored in:", out, "\nFor SponsorBlock and DeArrow, choose Import/Export All Options or All Other Data → Load from file. Keep this folder private; erase the restored plaintext exports once imported.")
	if _, ok := b.Exports[ublockExport]; ok {
		fmt.Fprintln(c.out, "For private uBlock Origin rules and settings, use Settings → Restore from file. The public filter lists are managed by Nix and reapplied on Firefox restart.")
	}
	fmt.Fprintln(c.out, "No system activation performed.")
	return nil
}
