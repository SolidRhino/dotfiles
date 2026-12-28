// Package setapp previews and reconciles the declared Setapp applications.
// A preview never calls setapp-cli; reconciliation is limited to the exact
// approved inventory and revalidates it before every single-app operation.
package setapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"golang.org/x/text/cases"
)

const wrongUser = "Run just switch as the configured macOS user, not root"

type options struct {
	mode, appsJSON, user, applications, cli string
	help                                    bool
}

type plan struct {
	Ready                      bool
	Reason, App                string
	Installed, Install, Remove []string
}

func (p plan) jsonValue() any {
	if !p.Ready {
		return struct {
			Ready  bool   `json:"ready"`
			Reason string `json:"reason"`
		}{p.Ready, p.Reason}
	}
	return struct {
		Ready     bool     `json:"ready"`
		App       string   `json:"app"`
		Installed []string `json:"installed"`
		Install   []string `json:"install"`
		Remove    []string `json:"remove"`
	}{p.Ready, p.App, p.Installed, p.Install, p.Remove}
}

func (p plan) equals(other plan) bool {
	return p.Ready == other.Ready && p.Reason == other.Reason && p.App == other.App &&
		slices.Equal(p.Installed, other.Installed) &&
		slices.Equal(p.Install, other.Install) &&
		slices.Equal(p.Remove, other.Remove)
}

// Full Unicode folding is needed for parity with Python's str.casefold,
// including names such as Straße/STRASSE or ligatures; ToLower is insufficient.
func fold(name string) string { return cases.Fold().String(name) }

func names(items []string) (map[string]string, error) {
	result := make(map[string]string, len(items))
	for _, name := range items {
		if !utf8.ValidString(name) || name == "" || strings.TrimSpace(name) != name ||
			strings.HasPrefix(name, "-") || strings.Contains(name, "/") ||
			strings.IndexFunc(name, func(ch rune) bool { return ch < 32 || ch == 127 }) >= 0 {
			return nil, fmt.Errorf("Invalid Setapp app name: %q", name)
		}
		key := fold(name)
		if _, exists := result[key]; exists {
			return nil, fmt.Errorf("Duplicate Setapp app name: %s", name)
		}
		result[key] = name
	}
	return result, nil
}

func inventory(applications, home string) (map[string]string, error) {
	installed := []string{}
	for _, dir := range []string{
		filepath.Join(applications, "Setapp"),
		filepath.Join(home, "Applications", "Setapp"),
	} {
		st, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("Refusing a symlinked Setapp directory: %s", dir)
		}
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			// Path.suffix in the previous implementation also ignored ".app".
			if !strings.HasSuffix(name, ".app") || name == ".app" {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("Unexpected Setapp application entry: %s", filepath.Join(dir, name))
			}
			installed = append(installed, strings.TrimSuffix(name, ".app"))
		}
	}
	return names(installed)
}

func statKind(path string, match func(os.FileInfo) bool) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return match(info), nil
}

func sortedKeys(items map[string]string) []string {
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func difference(first, second map[string]string) []string {
	result := []string{}
	for _, key := range sortedKeys(first) {
		if _, exists := second[key]; !exists {
			result = append(result, first[key])
		}
	}
	return result
}

// Use the real UID rather than a caller-controlled USER environment variable.
func checkUser(uid int, expected string) error {
	if uid == 0 || os.Geteuid() == 0 {
		return errors.New(wrongUser)
	}
	account, err := user.LookupId(strconv.Itoa(uid))
	if err != nil || account.Username != expected {
		return errors.New(wrongUser)
	}
	return nil
}

func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err == nil {
		return home, nil
	}
	account, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || account.HomeDir == "" {
		return "", errors.New("Cannot determine local home directory")
	}
	return account.HomeDir, nil
}

func makePlan(opts options, desired map[string]string, home string) (plan, error) {
	app := ""
	for _, path := range []string{
		filepath.Join(opts.applications, "Setapp.app"),
		filepath.Join(home, "Applications", "Setapp.app"),
	} {
		exists, err := statKind(path, func(info os.FileInfo) bool { return info.IsDir() })
		if err != nil {
			return plan{}, err
		}
		if exists {
			app = path
			break
		}
	}
	if app == "" {
		return plan{Reason: "Setapp is not installed"}, nil
	}
	db := filepath.Join(home, "Library", "Application Support", "Setapp", "Default", "Databases", "Apps.sqlite")
	exists, err := statKind(db, func(info os.FileInfo) bool { return info.Mode().IsRegular() })
	if err != nil {
		return plan{}, err
	}
	if !exists {
		return plan{Reason: "Open Setapp and sign in first"}, nil
	}
	if err := checkUser(os.Getuid(), opts.user); err != nil {
		return plan{}, err
	}
	installed, err := inventory(opts.applications, home)
	if err != nil {
		return plan{}, err
	}
	return plan{
		Ready:     true,
		App:       app,
		Installed: sortedKeys(installed),
		Install:   difference(desired, installed),
		Remove:    difference(installed, desired),
	}, nil
}

type polling struct {
	attempts int
	wait     func()
}

func sameInventory(actual map[string]string, expected map[string]struct{}) bool {
	if len(actual) != len(expected) {
		return false
	}
	for key := range actual {
		if _, exists := expected[key]; !exists {
			return false
		}
	}
	return true
}

func apply(opts options, desired map[string]string, home string, approved plan, out, stderr io.Writer, poll polling) error {
	current, err := makePlan(opts, desired, home)
	if err != nil {
		return err
	}
	if !current.equals(approved) {
		return errors.New("Setapp inventory changed after preview; run just diff again")
	}
	if len(approved.Install) == 0 && len(approved.Remove) == 0 {
		_, err := fmt.Fprintln(out, "Setapp: declared apps already match")
		return err
	}
	// Execute the exact file inspected, even for a relative --cli fixture.
	cli, err := filepath.Abs(opts.cli)
	if err != nil {
		return err
	}
	exists, err := statKind(cli, func(info os.FileInfo) bool { return info.Mode().IsRegular() })
	if err != nil {
		return err
	}
	if !exists || unix.Access(cli, unix.X_OK) != nil {
		return errors.New("setapp-cli missing after Homebrew activation")
	}
	expected := make(map[string]struct{}, len(approved.Installed))
	for _, key := range approved.Installed {
		expected[key] = struct{}{}
	}
	actual := func() (map[string]string, error) { return inventory(opts.applications, home) }
	verify := func() error {
		current, err := makePlan(opts, desired, home)
		if err != nil {
			return err
		}
		drift := errors.New("Setapp inventory or sign-in state changed; run just diff again")
		if !current.Ready || current.App != approved.App || len(current.Installed) != len(expected) {
			return drift
		}
		for _, key := range current.Installed {
			if _, exists := expected[key]; !exists {
				return drift
			}
		}
		// Check both reads before proceeding, not just the later one: even a
		// transient inventory change invalidates this exact approval.
		have, err := actual()
		if err != nil {
			return err
		}
		if !sameInventory(have, expected) {
			return drift
		}
		return nil
	}
	change := func(verb, name string) error {
		if err := verify(); err != nil {
			return err
		}
		// Never use bulk cleanup, bundle install or --replace. A failed
		// single-app install stops all removals, and stdin stays closed.
		cmd := exec.Command(cli, verb, "--setapp-path", approved.App, name)
		cmd.Stdout, cmd.Stderr = out, stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("Setapp %s failed: %s: %w", verb, name, err)
		}
		key := fold(name)
		if verb == "install" {
			expected[key] = struct{}{}
		} else {
			delete(expected, key)
		}
		// Verify the actual filesystem, not just the CLI exit code.
		for i := 0; i < poll.attempts; i++ {
			have, err := actual()
			if err != nil {
				return err
			}
			if sameInventory(have, expected) {
				return nil
			}
			poll.wait()
		}
		return fmt.Errorf("Setapp %s did not reach expected inventory: %s", verb, name)
	}
	for _, app := range approved.Install {
		if err := change("install", app); err != nil {
			return err
		}
	}
	for _, app := range approved.Remove {
		if err := change("remove", app); err != nil {
			return err
		}
	}
	if err := verify(); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "Setapp: declared apps reconciled")
	return err
}

// Run accepts the previous setapp-sync.py command's plan/apply protocol.
// Callers print the returned error once; plan writes only JSON to stdout.
func Run(args []string, in io.Reader, out, stderr io.Writer) error {
	err := run(args, in, out, stderr, polling{attempts: 30, wait: func() { time.Sleep(time.Second) }})
	if err != nil {
		return fmt.Errorf("Setapp: %w", err)
	}
	return nil
}

func run(args []string, in io.Reader, out, stderr io.Writer, poll polling) error {
	opts, err := parseOptions(args)
	if err != nil {
		return err
	}
	if opts.help {
		_, err := fmt.Fprintln(out, "Usage: setapp plan|apply APPS_JSON --user USER [--applications PATH] [--cli PATH]")
		return err
	}
	desired, err := declaration([]byte(opts.appsJSON))
	if err != nil {
		return err
	}
	if opts.mode == "apply" {
		approved, err := readApproved(in)
		if err != nil {
			return err
		}
		if !approved.Ready {
			// An approved skip must remain a skip even if activation just
			// installed Setapp or its sign-in state changed meanwhile.
			_, err = fmt.Fprintln(out, "Setapp: skipped ("+approved.Reason+"); re-run switch after signing in.")
			return err
		}
		home, err := homeDir()
		if err != nil {
			return err
		}
		return apply(opts, desired, home, approved, out, stderr, poll)
	}
	home, err := homeDir()
	if err != nil {
		return err
	}
	p, err := makePlan(opts, desired, home)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(p.jsonValue())
}
