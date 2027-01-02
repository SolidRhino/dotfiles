package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/privatefile"
)

const maxAddonExport = 16 << 20
const ublockExport = "ublock-settings.json"
const refinedGitHubExport = "refined-github-options.json"

var addonExports = []struct {
	name, title string
	required    bool
}{
	{"sponsorblock-options.json", "SponsorBlock All Options", true},
	{"sponsorblock-data.json", "SponsorBlock All Other Data", false},
	{"dearrow-options.json", "DeArrow All Options", true},
	{"dearrow-data.json", "DeArrow All Other Data", false},
	{ublockExport, "uBlock Origin Back up to file", false},
	{refinedGitHubExport, "Refined GitHub Export options", false},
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
		switch x.name {
		case ublockExport:
			if e := validateUblockExport(raw); e != nil {
				return e
			}
		case refinedGitHubExport:
			// webext-options-sync writes the manifest name into this native export.
			var identity string
			if json.Unmarshal(obj["__webextOptionsSync"], &identity) != nil || identity != "Refined GitHub" {
				return errors.New("expected a Refined GitHub JSON options export")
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

// Do not silently drop previously configured recovery recipients. Metadata
// supplies the public recipient names only; never trust it to grant new access.
func firefoxBackupRecipients(cipher []byte) ([]string, error) {
	var envelope struct {
		SOPS struct {
			Age []struct {
				Recipient string `json:"recipient"`
			} `json:"age"`
		} `json:"sops"`
	}
	if json.Unmarshal(cipher, &envelope) != nil || len(envelope.SOPS.Age) == 0 {
		return nil, errors.New("cannot identify existing Firefox backup recipients")
	}
	var keys []string
	for _, age := range envelope.SOPS.Age {
		if !recipientPattern.MatchString(age.Recipient) || len(age.Recipient) > 4096 {
			return nil, errors.New("invalid existing Firefox backup recipient")
		}
		keys = append(keys, age.Recipient)
	}
	return recipients(strings.Join(keys, ","))
}

func firefoxBackupAction(root, action string, c console) error {
	if action != "firefox-backup" && action != "firefox-restore" && action != "firefox-update" && action != "firefox-guided-backup" {
		return errors.New("unknown Firefox backup action")
	}
	dest, e := firefoxBackupPath(root)
	if e != nil {
		return e
	}
	if action == "firefox-guided-backup" {
		return guidedFirefoxBackup(root, dest, c)
	}
	if action == "firefox-update" {
		return updateFirefoxBackup(root, dest, c)
	}
	if action == "firefox-backup" {
		b := addonBackup{Version: 1, Exports: map[string][]byte{}}
		old, e := os.ReadFile(dest)
		exists := e == nil
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		var oldKeys []string
		if exists {
			plain, e := decrypt(root, old)
			if e != nil || json.Unmarshal(plain, &b) != nil || validateAddonBackup(b) != nil {
				return errors.New("refusing to overwrite an invalid or inaccessible Firefox backup")
			}
			oldKeys, e = firefoxBackupRecipients(old)
			if e != nil {
				return e
			}
		}
		fmt.Fprintln(c.out, "Export SponsorBlock and DeArrow options using Save to file, optionally uBlock Origin using Settings → Back up to file, and Refined GitHub using Export options → Export. Save outside Git and set each file to mode 600 (chmod 600). Refined GitHub exports may include access tokens. Do not paste private IDs or tokens into this terminal.")
		for _, x := range addonExports {
			suffix := " (Enter to skip)"
			if x.required {
				suffix = " (required)"
			} else if _, ok := b.Exports[x.name]; ok {
				suffix = " (Enter to keep encrypted copy)"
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
		if exists {
			fmt.Fprintln(c.out, "Existing backup public recipients:", strings.Join(oldKeys, ", "))
			fmt.Fprintln(c.out, "Re-enter trusted recovery/device recipients to retain their access.")
		}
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
		var removed []string
		selected := map[string]bool{}
		for _, key := range keys {
			selected[key] = true
		}
		for _, key := range oldKeys {
			if !selected[key] {
				removed = append(removed, key)
			}
		}
		if len(removed) > 0 {
			fmt.Fprintln(c.out, "Recovery/device recipients losing access:", strings.Join(removed, ", "))
			if !c.confirm("Remove these recipients from the new backup?") {
				return errors.New("cancelled")
			}
		}
		if !c.confirm("Save this encrypted Firefox add-on backup? Provided files replace matching entries; skipped optional exports are retained. Existing ciphertext will be replaced; original exports are not modified.") {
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
	fmt.Fprintln(c.out, "Exports restored in:", out, "\nImport checklist (only saved exports):")
	for _, x := range addonExports {
		if _, ok := b.Exports[x.name]; ok {
			fmt.Fprintf(c.out, "  %s: %s\n", x.title, filepath.Join(out, x.name))
		}
	}
	fmt.Fprintln(c.out, "For SponsorBlock and DeArrow, choose Import/Export All Options or All Other Data → Load from file for the matching export. Keep this folder private; erase the restored plaintext exports once imported.")
	if _, ok := b.Exports[ublockExport]; ok {
		fmt.Fprintln(c.out, "For private uBlock Origin rules and settings, use Settings → Restore from file. The public filter lists are managed by Nix and reapplied on Firefox restart.")
	}
	if _, ok := b.Exports[refinedGitHubExport]; ok {
		fmt.Fprintln(c.out, "For Refined GitHub, choose Export options → Import on the corresponding GitHub domain. The export may contain access tokens; keep it private.")
	}
	fmt.Fprintln(c.out, "No system activation performed.")
	return nil
}

// Incremental updates retain the existing authenticated envelope entries and
// recovery recipients. The destination is replaced only after a round-trip.
func updateFirefoxBackup(root, dest string, c console) error {
	old, err := os.ReadFile(dest)
	if os.IsNotExist(err) {
		return errors.New("create a full Firefox add-on backup first")
	}
	if err != nil {
		return err
	}
	var b addonBackup
	plain, err := decrypt(root, old)
	if err != nil || json.Unmarshal(plain, &b) != nil || validateAddonBackup(b) != nil {
		return errors.New("refusing to overwrite an invalid or inaccessible Firefox backup")
	}
	keys, err := firefoxBackupRecipients(old)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Select one export to replace; all other exports are retained:")
	for i, x := range addonExports {
		fmt.Fprintf(c.out, "  %d. %s\n", i+1, x.title)
	}
	choice, err := c.ask("Export number (Enter to cancel): ")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(choice)
	if err != nil || n < 1 || n > len(addonExports) {
		return errors.New("cancelled or invalid export selection")
	}
	selected := addonExports[n-1]
	path, err := c.ask(selected.title + " file path (Enter to cancel): ")
	if err != nil {
		return err
	}
	if path == "" {
		return errors.New("cancelled")
	}
	if strings.HasPrefix(path, "~/") {
		home, e := os.UserHomeDir()
		if e != nil {
			return e
		}
		path = filepath.Join(home, path[2:])
	}
	fmt.Fprintln(c.out, "Existing public recovery recipients (retained):", strings.Join(keys, ", "))
	if !c.confirm("Secure the selected export file if needed, replace only this encrypted entry, and retain these recovery recipients?") {
		return errors.New("cancelled")
	}
	repo, err := os.Stat(root)
	if err != nil {
		return err
	}
	data, err := privatefile.ReadAndSecure(repo, path)
	if err != nil {
		return errors.New("export must be a stable regular owner-controlled file outside Git; shared-writable files, links and oversized files are refused")
	}
	b.Exports[selected.name] = data
	if err = validateAddonBackup(b); err != nil {
		return err
	}
	plain, err = json.Marshal(b)
	if err != nil {
		return err
	}
	cipher, err := encrypt(root, plain, keys)
	if err != nil {
		return err
	}
	roundtrip, err := decrypt(root, cipher)
	if err != nil || !bytes.Equal(plain, roundtrip) {
		return errors.New("encryption round-trip failed; no backup written")
	}
	if err = atomicWrite(dest, cipher, old, true); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Encrypted Firefox add-on backup updated and verified. Other exports and recovery recipients retained. Original export remains owner-only; remove it after verification. Only personal/firefox/addons.json.enc should be committed; no push performed.")
	return nil
}
