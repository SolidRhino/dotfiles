package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/privatefile"
	"golang.org/x/sys/unix"
)

// Match native filenames from the pinned extensions. Do not inspect unrelated
// JSON files (or guess a storage area from an arbitrary JSON object).
var datedFirefoxExport = regexp.MustCompile(`^(SponsorBlockConfig|SponsorBlockOtherData|DeArrowConfig|DeArrowOtherData)_[0-9]{4}-[0-9]{2}-[0-9]{2}_[0-9]{2}\.[0-9]{2}\.[0-9]{2}(?: ?\([0-9]+\))?\.json$`)
var refinedFirefoxExport = regexp.MustCompile(`^Refined GitHub options(?: ?\([0-9]+\))?\.json$`)

func firefoxExportName(name string) string {
	for _, x := range addonExports {
		if name == x.name {
			return x.name
		}
	}
	if refinedFirefoxExport.MatchString(name) {
		return refinedGitHubExport
	}
	m := datedFirefoxExport.FindStringSubmatch(name)
	if len(m) == 0 {
		return ""
	}
	return map[string]string{"SponsorBlockConfig": "sponsorblock-options.json", "SponsorBlockOtherData": "sponsorblock-data.json", "DeArrowConfig": "dearrow-options.json", "DeArrowOtherData": "dearrow-data.json"}[m[1]]
}

func guidedExportFolder(root, path string) (string, error) {
	if path == "" {
		personal, err := personalPath(root)
		if err != nil {
			return "", err
		}
		parent := filepath.Dir(personal)
		if err = os.MkdirAll(parent, 0700); err != nil {
			return "", err
		}
		path, err = os.MkdirTemp(parent, "firefox-addon-export-")
		if err != nil {
			return "", err
		}
	} else if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	abs, err := filepath.Abs(path)
	if err != nil || inside(root, abs) {
		return "", errors.New("export folder must be outside this Git checkout")
	}
	var st unix.Stat_t
	if unix.Lstat(abs, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Getuid()) || st.Mode&0077 != 0 {
		return "", errors.New("select an owner-only export folder, not a symlink")
	}
	return abs, nil
}

func guidedFirefoxBackup(root, dest string, c console) error {
	b := addonBackup{Version: 1, Exports: map[string][]byte{}}
	old, err := os.ReadFile(dest)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var keys []string
	if exists {
		plain, e := decrypt(root, old)
		if e != nil || json.Unmarshal(plain, &b) != nil || validateAddonBackup(b) != nil {
			return errors.New("refusing to overwrite an invalid or inaccessible Firefox backup")
		}
		keys, err = firefoxBackupRecipients(old)
		if err != nil {
			return err
		}
	}
	folder, err := c.ask("Private export folder (Enter to create a fresh folder): ")
	if err != nil {
		return err
	}
	folder, err = guidedExportFolder(root, folder)
	if err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Save or move the native JSON downloads into this private folder:", folder)
	fmt.Fprintln(c.out, "SponsorBlock and DeArrow: All Options → Save to file; optionally All Other Data → Save to file. Refined GitHub (github.com): Export options → Export. You can also include a uBlock Origin export named ublock-settings.json.")
	if !c.confirm("Finished exporting to this folder?") {
		return errors.New("cancelled; export folder retained")
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return errors.New("cannot list the selected export folder")
	}
	found := map[string]string{}
	for _, item := range entries {
		name := firefoxExportName(item.Name())
		if name == "" {
			continue
		}
		if _, ok := found[name]; ok {
			return errors.New("multiple matching exports for the same storage area; retain exactly one in the private folder")
		}
		found[name] = filepath.Join(folder, item.Name())
	}
	if len(found) == 0 {
		return errors.New("no recognized native Firefox add-on exports found")
	}
	fmt.Fprintln(c.out, "Exports to save:")
	for _, x := range addonExports {
		if _, ok := found[x.name]; ok {
			fmt.Fprintln(c.out, "  "+x.title)
		} else if _, ok := b.Exports[x.name]; !ok && x.required {
			return errors.New("a new backup requires both SponsorBlock and DeArrow All Options exports")
		}
	}
	if !exists {
		kp, e := keyPath(root)
		if e != nil {
			return e
		}
		keys, e = publicRecipients(root, kp)
		if e != nil {
			return e
		}
		fmt.Fprintln(c.out, "Local public recovery recipients:", strings.Join(keys, ", "))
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
	}
	fmt.Fprintln(c.out, "Public recovery recipients (retained for an existing backup):", strings.Join(keys, ", "))
	if !c.confirm("Secure the recognized exports if needed, encrypt them together and retain all other entries?") {
		return errors.New("cancelled; export folder retained")
	}
	repo, err := os.Stat(root)
	if err != nil {
		return err
	}
	// Recheck the folder after confirmation. The private-file reader checks
	// every actual inode and rejects hardlinks, symlinks, and unsafe permissions.
	if _, err = guidedExportFolder(root, folder); err != nil {
		return err
	}
	for _, x := range addonExports {
		path, ok := found[x.name]
		if !ok {
			continue
		}
		data, e := privatefile.ReadAndSecure(repo, path)
		if e != nil {
			return errors.New("unsafe recognized export; no encrypted backup written")
		}
		b.Exports[x.name] = data
	}
	if err = validateAddonBackup(b); err != nil {
		return err
	}
	plain, err := json.Marshal(b)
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
	if err = atomicWrite(dest, cipher, old, exists); err != nil {
		return err
	}
	fmt.Fprintln(c.out, "Encrypted Firefox add-on backup saved and verified. Other exports and existing recovery recipients retained. Only personal/firefox/addons.json.enc should be committed. Remove the plaintext exports from the private folder after verification; no files deleted or pushed.")
	return nil
}
