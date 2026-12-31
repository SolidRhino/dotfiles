// Package vscode reconciles the default local VS Code extension profile with
// pinned, writable VSIX installs. Preview and doctor never mutate inventory.
package vscode

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/SolidRhino/dotfiles/tui/internal/plistread"
)

var (
	extensionID    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*\.[a-z0-9][a-z0-9-]*$`)
	versionPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)+(?:[-+][a-zA-Z0-9.-]+)?$`)
	storePath      = regexp.MustCompile(`^/nix/store/[a-z0-9]{32}-[^/]+\.vsix$`)
)

const maxMetadata = 32 << 20 // the extension index and package JSON are metadata, not payloads

type extension struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	VSIX    string `json:"vsix"`
}

type manifest struct {
	EditorVersion string      `json:"editorVersion"`
	Extensions    []extension `json:"extensions"`
}

type installation struct {
	ID   string  `json:"id"`
	From *string `json:"from"`
	To   string  `json:"to"`
}

type reconciliation struct {
	Installed map[string]string `json:"installed"`
	Install   []installation    `json:"install"`
	Remove    []string          `json:"remove"`
}

type editorStatus struct {
	Expected string  `json:"expected"`
	Actual   *string `json:"actual"`
}

type report struct {
	reconciliation
	Editor editorStatus `json:"editor"`
}

func normalizeID(value string) (string, error) {
	id := strings.ToLower(value)
	if !extensionID.MatchString(id) {
		return "", errors.New("invalid extension ID")
	}
	return id, nil
}

func validateVersion(value string) error {
	if !versionPattern.MatchString(value) {
		return errors.New("invalid extension version")
	}
	return nil
}

// decode requires exactly one JSON value, and bounds input so malformed
// metadata cannot exhaust memory. The approved plan is compared structurally.
func decode(r io.Reader, dst any) error {
	data, err := io.ReadAll(io.LimitReader(r, maxMetadata+1))
	if err != nil {
		return err
	}
	if len(data) > maxMetadata {
		return errors.New("metadata exceeds size limit")
	}
	return json.Unmarshal(data, dst)
}

func desired(m manifest) (map[string]extension, error) {
	if err := validateVersion(m.EditorVersion); err != nil {
		return nil, err
	}
	if m.Extensions == nil {
		return nil, errors.New("manifest extensions must be an array")
	}
	wanted := make(map[string]extension, len(m.Extensions))
	for _, e := range m.Extensions {
		id, err := normalizeID(e.ID)
		if err != nil {
			return nil, err
		}
		if err := validateVersion(e.Version); err != nil {
			return nil, err
		}
		if _, ok := wanted[id]; ok || !storePath.MatchString(e.VSIX) || strings.ContainsAny(e.VSIX, "\x00\r\n") {
			return nil, fmt.Errorf("duplicate ID or invalid VSIX store path: %s", id)
		}
		e.ID = id
		wanted[id] = e
	}
	return wanted, nil
}

func addInventory(inventory map[string]string, rawID, version string) error {
	id, err := normalizeID(rawID)
	if err != nil {
		return errors.New("unexpected extension inventory: invalid ID")
	}
	if _, exists := inventory[id]; exists {
		return errors.New("unexpected extension inventory: duplicate ID")
	}
	if err := validateVersion(version); err != nil {
		return errors.New("unexpected extension inventory: invalid version")
	}
	inventory[id] = version
	return nil
}

func parseInventory(output string) (map[string]string, error) {
	result := map[string]string{}
	if output == "" {
		return result, nil
	}
	output = strings.TrimSuffix(output, "\n")
	for _, line := range strings.Split(output, "\n") {
		id, version, ok := strings.Cut(strings.TrimSpace(line), "@")
		if !ok {
			return nil, errors.New("unexpected extension inventory")
		}
		if err := addInventory(result, id, version); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// A CLI absence on first activation is expected. An existing unreadable or
// nonexecutable file is treated like the Python helper: use the profile cache
// for preview, but refuse apply.
func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && syscall.Access(path, 1) == nil // X_OK
}

func localInventory(root string) (map[string]string, error) {
	result := map[string]string{}
	index := filepath.Join(root, "extensions.json")
	info, err := os.Stat(index)
	if err == nil && info.Mode().IsRegular() {
		file, err := os.Open(index)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		var items []struct {
			Identifier struct {
				ID string `json:"id"`
			} `json:"identifier"`
			Version string `json:"version"`
		}
		if err := decode(file, &items); err != nil {
			return nil, err
		}
		if items == nil {
			return nil, errors.New("invalid VS Code extension inventory")
		}
		for _, item := range items {
			if err := addInventory(result, item.Identifier.ID, item.Version); err != nil {
				return nil, err
			}
		}
		return result, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	children, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	if len(children) != 0 {
		return nil, errors.New("VS Code extension directory exists without an inventory; open VS Code first.")
	}
	return result, nil
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func plan(wanted map[string]extension, current map[string]string) reconciliation {
	p := reconciliation{Installed: current, Install: []installation{}, Remove: []string{}}
	for _, key := range sortedKeys(wanted) {
		entry := wanted[key]
		have, exists := current[key]
		if exists && have == entry.Version {
			continue
		}
		i := installation{ID: key, To: entry.Version}
		if exists {
			i.From = &have
		}
		p.Install = append(p.Install, i)
	}
	for _, key := range sortedKeys(current) {
		if _, ok := wanted[key]; !ok {
			p.Remove = append(p.Remove, key)
		}
	}
	return p
}

// Resolve the same application bundle used by the official launcher, including
// the Homebrew symlink, before checking its version or portable data directory.
func bundleContents(cli string) (string, error) {
	// EvalSymlinks alone preserves relative paths; resolve to the absolute
	// four-level Contents/Resources/app/bin/code layout, as pathlib.resolve.
	absolute, err := filepath.Abs(cli)
	if err != nil {
		return "", err
	}
	path, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	contents, ok := contentsFromCLI(path)
	if !ok {
		return "", errors.New("VS Code CLI does not resolve to an application bundle.")
	}
	return contents, nil
}

func contentsFromCLI(path string) (string, bool) {
	for _, part := range []string{"code", "bin", "app", "Resources"} {
		if filepath.Base(path) != part {
			return "", false
		}
		path = filepath.Dir(path)
	}
	return path, filepath.Base(path) == "Contents" && filepath.Ext(filepath.Dir(path)) == ".app"
}

// Resolve the existing ancestors of an absent CLI, retaining the missing
// suffix. A dangling symlink (including an ancestor) is not an absent CLI.
func resolveMissingCLI(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, os.ErrNotExist) {
		return resolved, err
	}
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		return "", err
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	resolved, err = resolveMissingCLI(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(path)), nil
}

// macOS bundle plist may be XML or binary. Read it without launching
// VS Code, using the same metadata for diagnostics and mutation guards.
func editorVersion(cli string) (*string, error) {
	if !executable(cli) {
		return nil, nil
	}
	contents, err := bundleContents(cli)
	if err != nil {
		return nil, err
	}
	plist := filepath.Join(contents, "Info.plist")
	file, err := os.Open(plist)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxMetadata+1))
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(data) > maxMetadata {
		return nil, errors.New("VS Code editor metadata exceeds size limit")
	}
	version, err := plistVersion(data)
	if err != nil {
		return nil, err
	}
	return &version, nil
}

func plistVersion(data []byte) (string, error) {
	var values map[string]any
	if err := plistread.Decode(data, &values); err != nil {
		return "", errors.New("invalid VS Code Info.plist")
	}
	version, ok := values["CFBundleShortVersionString"].(string)
	if !ok {
		return "", errors.New("invalid VS Code editor version")
	}
	return version, validateVersion(version)
}

func verifyArchive(key string, e extension, wanted map[string]extension) error {
	file, err := zip.OpenReader(e.VSIX)
	if err != nil {
		return err
	}
	defer file.Close()
	var metadata *zip.File
	for _, member := range file.File {
		if member.Name != "extension/package.json" {
			continue
		}
		if metadata != nil {
			return fmt.Errorf("duplicate VSIX package metadata for %s", key)
		}
		metadata = member
	}
	if metadata == nil || metadata.UncompressedSize64 > maxMetadata {
		return fmt.Errorf("missing or oversized VSIX package metadata for %s", key)
	}
	reader, err := metadata.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	var pkg struct {
		Publisher    string          `json:"publisher"`
		Name         string          `json:"name"`
		Version      string          `json:"version"`
		Dependencies json.RawMessage `json:"extensionDependencies"`
		Pack         json.RawMessage `json:"extensionPack"`
	}
	if err = decode(reader, &pkg); err != nil {
		return err
	}
	id, err := normalizeID(pkg.Publisher + "." + pkg.Name)
	if err != nil || id != key || pkg.Version != e.Version {
		return fmt.Errorf("VSIX identity mismatch for %s", key)
	}
	for _, raw := range []json.RawMessage{pkg.Dependencies, pkg.Pack} {
		if raw == nil {
			continue
		}
		var dependencies []string
		if err := decode(bytes.NewReader(raw), &dependencies); err != nil || dependencies == nil {
			return fmt.Errorf("invalid VSIX dependencies for %s", key)
		}
		for _, dependency := range dependencies {
			dep, err := normalizeID(dependency)
			if err != nil {
				return err
			}
			if _, declared := wanted[dep]; !declared && !strings.HasPrefix(dep, "vscode.") {
				return fmt.Errorf("%s requires undeclared extension %s", key, dep)
			}
		}
	}
	return nil
}

func verifyArchives(wanted map[string]extension) error {
	for _, key := range sortedKeys(wanted) {
		if err := verifyArchive(key, wanted[key], wanted); err != nil {
			return err
		}
	}
	return nil
}

type runner struct {
	cli, root   string
	out, stderr io.Writer
	// Inert test seam. In production these functions only run the exact CLI
	// executable selected by the caller, with the original argument list.
	list   func() (map[string]string, error)
	mutate func(args ...string) error
	verify func(map[string]extension) error
}

// Only the default local profile is managed. Redirections would make the CLI
// inventory differ from the on-disk inventory used by doctor and fallback.
// Reject rather than silently switching profiles or comparing equal inventories
// from two distinct profiles. Never include environment values in diagnostics.
func (r runner) requireDefaultProfile() error {
	for _, key := range []string{"VSCODE_PORTABLE", "VSCODE_EXTENSIONS", "VSCODE_APPDATA", "VSCODE_DEV"} {
		if os.Getenv(key) != "" {
			return fmt.Errorf("Unsupported VS Code profile context: unset %s and run just diff again.", key)
		}
	}
	// First activation may not have installed the CLI yet. A cache-only plan
	// remains safe; apply checks the newly installed bundle before using it.
	// If the CLI exists, resolve its bundle even when it is not executable.
	contents, err := bundleContents(r.cli)
	if errors.Is(err, os.ErrNotExist) {
		absolute, absErr := filepath.Abs(r.cli)
		if absErr != nil {
			return fmt.Errorf("Cannot verify VS Code default profile: %w", absErr)
		}
		resolved, resolveErr := resolveMissingCLI(absolute)
		if resolveErr != nil {
			return fmt.Errorf("Cannot verify VS Code default profile: %w", resolveErr)
		}
		var knownBundle bool
		contents, knownBundle = contentsFromCLI(resolved)
		if !knownBundle {
			return nil
		}
	} else if err != nil {
		return err
	}
	// macOS portable mode is auto-detected beside the resolved .app, not
	// beside the Homebrew CLI symlink. Even an ambiguous entry is unsafe.
	portable := filepath.Join(filepath.Dir(filepath.Dir(contents)), "code-portable-data")
	if _, err := os.Lstat(portable); err == nil {
		return errors.New("Unsupported VS Code portable profile: code-portable-data exists beside the application; use the standard local installation.")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Cannot verify VS Code default profile: %w", err)
	}
	if _, err := os.Lstat(filepath.Dir(contents)); errors.Is(err, os.ErrNotExist) {
		return nil // known app path, but the app has not been installed
	} else if err != nil {
		return fmt.Errorf("Cannot verify VS Code default profile: %w", err)
	}
	return requireStableProduct(contents)
}

// The official CLI derives user data and extension locations from product.json.
// A VS Code-family app with the same version but different product metadata
// is not the standard stable Microsoft installation managed here.
func requireStableProduct(contents string) error {
	file, err := os.Open(filepath.Join(contents, "Resources", "app", "product.json"))
	if err != nil {
		return fmt.Errorf("Cannot verify VS Code product metadata: %w", err)
	}
	defer file.Close()
	var product struct {
		NameShort        string `json:"nameShort"`
		ApplicationName  string `json:"applicationName"`
		Quality          string `json:"quality"`
		BundleIdentifier string `json:"darwinBundleIdentifier"`
		DataFolderName   string `json:"dataFolderName"`
		Portable         string `json:"portable"`
	}
	if err := decode(file, &product); err != nil {
		return errors.New("Cannot verify VS Code product metadata.")
	}
	if product.NameShort != "Code" || product.ApplicationName != "code" || product.Quality != "stable" ||
		product.BundleIdentifier != "com.microsoft.VSCode" || product.DataFolderName != ".vscode" ||
		(product.Portable != "" && product.Portable != "code-portable-data") {
		return errors.New("Unsupported VS Code product: only the official stable default local profile is managed.")
	}
	return nil
}

func (r runner) command(args ...string) *exec.Cmd {
	cmd := exec.Command(r.cli, args...)
	// The official CLI may otherwise delegate to a remote editor when
	// invoked in an integrated terminal, bypassing our checked local app.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "VSCODE_IPC_HOOK_CLI=")
	})
	return cmd
}

func (r runner) installed() (map[string]string, error) {
	if err := r.requireDefaultProfile(); err != nil {
		return nil, err
	}
	if r.list != nil {
		return r.list()
	}
	if executable(r.cli) {
		cmd := r.command("--list-extensions", "--show-versions")
		cmd.Stderr = r.stderr
		output, err := cmd.Output()
		if err != nil {
			return nil, err
		}
		return parseInventory(string(output))
	}
	return localInventory(r.root)
}
func (r runner) requireEditorVersion(expected string) error {
	actual, err := editorVersion(r.cli)
	if err != nil {
		return fmt.Errorf("Cannot verify VS Code editor version: %w", err)
	}
	if actual == nil {
		return errors.New("VS Code CLI missing after Homebrew activation.")
	}
	if *actual != expected {
		return fmt.Errorf("VS Code editor version %s does not match pinned version %s; run just diff again.", *actual, expected)
	}
	return nil
}

func (r runner) run(expected string, args ...string) error {
	// The app can change after the initial check; recheck immediately before
	// each install or uninstall rather than relying on a stale preview.
	if err := r.requireEditorVersion(expected); err != nil {
		return err
	}
	if err := r.requireDefaultProfile(); err != nil {
		return err
	}
	if r.mutate != nil {
		return r.mutate(args...)
	}
	cmd := r.command(args...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = r.out, r.stderr, os.Stdin
	return cmd.Run()
}
func (r runner) check(wanted map[string]extension) error {
	if r.verify != nil {
		return r.verify(wanted)
	}
	return verifyArchives(wanted)
}

func matchingVersions(wanted map[string]extension, inventory map[string]string) bool {
	for id, entry := range wanted {
		if inventory[id] != entry.Version {
			return false
		}
	}
	return true
}
func extraIDs(wanted map[string]extension, inventory map[string]string) []string {
	extra := []string{}
	for _, id := range sortedKeys(inventory) {
		if _, ok := wanted[id]; !ok {
			extra = append(extra, id)
		}
	}
	return extra
}
func subset(ids, approved []string) bool {
	set := map[string]bool{}
	for _, id := range approved {
		set[id] = true
	}
	for _, id := range ids {
		if !set[id] {
			return false
		}
	}
	return true
}

// apply uses a newly computed plan, never the untrusted input fields, to
// direct mutations. Reject any discrepancy before verifying/installing.
func (r runner) apply(wanted map[string]extension, approved any, expected string) error {
	if err := r.requireEditorVersion(expected); err != nil {
		return err
	}
	current, err := r.installed()
	if err != nil {
		return err
	}
	p := plan(wanted, current)
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	var expectedPlan any
	if err := decode(bytes.NewReader(raw), &expectedPlan); err != nil {
		return err
	}
	if !reflect.DeepEqual(expectedPlan, approved) {
		return errors.New("VS Code extension inventory changed after preview; run just diff again.")
	}
	if err := r.check(wanted); err != nil {
		return err
	}
	if len(p.Install) != 0 {
		args := []string{"--force", "--do-not-include-pack-dependencies"}
		for _, i := range p.Install {
			args = append(args, "--install-extension", wanted[i.ID].VSIX)
		}
		if err := r.run(expected, args...); err != nil {
			return err
		}
	}
	after, err := r.installed()
	if err != nil {
		return err
	}
	if !matchingVersions(wanted, after) {
		return errors.New("VS Code did not install every pinned version; no undeclared extensions removed.")
	}
	if !reflect.DeepEqual(extraIDs(wanted, after), p.Remove) {
		return errors.New("Extension inventory drifted during installation; no undeclared extensions removed.")
	}
	for _, key := range p.Remove {
		if _, ok := after[key]; !ok {
			continue
		}
		if err := r.run(expected, "--uninstall-extension", key); err != nil {
			return err
		}
		after, err = r.installed()
		if err != nil {
			return err
		}
		if !matchingVersions(wanted, after) {
			return errors.New("Removing an extension affected a declared dependency; stop and run just diff.")
		}
		if !subset(extraIDs(wanted, after), p.Remove) {
			return errors.New("Unexpected extensions appeared; stop and run just diff.")
		}
	}
	after, err = r.installed()
	if err != nil {
		return err
	}
	if !matchingVersions(wanted, after) || len(after) != len(wanted) {
		return errors.New("VS Code extension inventory does not match the declaration.")
	}
	_, err = fmt.Fprintln(r.out, "VS Code pinned extensions match.")
	return err
}

// Run is the CLI entry point. Its arguments and JSON contract match the
// existing vscode-sync.py helper: MODE MANIFEST [--cli PATH] [--user USER].
// check needs no user or CLI and only inspects the pinned archives.
func Run(args []string, in io.Reader, out, stderr io.Writer) error {
	if len(args) < 2 {
		return errors.New("VS Code sync: expected MODE MANIFEST [--cli PATH] [--user USER]")
	}
	mode := args[0]
	if mode != "plan" && mode != "apply" && mode != "check" && mode != "doctor" {
		return errors.New("VS Code sync: expected plan, apply, check or doctor")
	}
	var m manifest
	if err := decode(strings.NewReader(args[1]), &m); err != nil {
		return fmt.Errorf("VS Code sync: invalid manifest: %w", err)
	}
	wanted, err := desired(m)
	if err != nil {
		return fmt.Errorf("VS Code sync: %w", err)
	}
	flags := flag.NewFlagSet("vscode", flag.ContinueOnError)
	flags.SetOutput(stderr)
	cli := flags.String("cli", "", "VS Code CLI")
	configuredUser := flags.String("user", "", "configured user")
	if err := flags.Parse(args[2:]); err != nil {
		return fmt.Errorf("VS Code sync: %w", err)
	}
	if flags.NArg() != 0 {
		return errors.New("VS Code sync: unexpected arguments")
	}
	if mode == "check" {
		if err := verifyArchives(wanted); err != nil {
			return fmt.Errorf("VS Code sync: %w", err)
		}
		return nil
	}
	lookup, lookupErr := user.LookupId(fmt.Sprint(os.Getuid()))
	username := ""
	if lookupErr == nil {
		username = lookup.Username
	} else if runtime.GOOS == "darwin" {
		raw, idErr := exec.Command("/usr/bin/id", "-un").Output()
		if idErr == nil {
			username = strings.TrimSpace(string(raw))
		}
	}
	// The reconciliation may never operate as root, even if a caller
	// supplies root as the configured user.
	if username == "" || os.Getuid() == 0 || os.Geteuid() != os.Getuid() || *cli == "" || *configuredUser != username {
		return errors.New("VS Code sync: VS Code reconciliation must run as the configured user, not root.")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("VS Code sync: %w", err)
	}
	r := runner{cli: *cli, root: filepath.Join(home, ".vscode", "extensions"), out: out, stderr: stderr}
	writeJSON := func(value any) error { return json.NewEncoder(out).Encode(value) }
	switch mode {
	case "doctor":
		if err = r.requireDefaultProfile(); err != nil {
			break
		}
		var current map[string]string
		current, err = localInventory(r.root)
		if err == nil {
			var actual *string
			actual, err = editorVersion(*cli)
			if err == nil {
				err = writeJSON(report{reconciliation: plan(wanted, current), Editor: editorStatus{Expected: m.EditorVersion, Actual: actual}})
			}
		}
	case "plan":
		var current map[string]string
		current, err = r.installed()
		if err == nil {
			err = writeJSON(plan(wanted, current))
		}
	case "apply":
		var approved any
		err = decode(in, &approved)
		if err == nil {
			err = r.apply(wanted, approved, m.EditorVersion)
		}
	}
	if err != nil {
		return fmt.Errorf("VS Code sync: %w", err)
	}
	return nil
}
