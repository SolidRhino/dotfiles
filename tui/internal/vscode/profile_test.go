package vscode

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clearProfileOverrides(t *testing.T) {
	t.Helper()
	for _, key := range []string{"VSCODE_PORTABLE", "VSCODE_EXTENSIONS", "VSCODE_APPDATA", "VSCODE_DEV"} {
		t.Setenv(key, "")
	}
}

func TestRunRejectsRedirectedProfile(t *testing.T) {
	clearProfileOverrides(t)
	for _, variable := range []string{"VSCODE_PORTABLE", "VSCODE_EXTENSIONS", "VSCODE_APPDATA", "VSCODE_DEV"} {
		t.Run(variable, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			log := filepath.Join(home, "cli-log")
			t.Setenv("FIXTURE_LOG", log)
			cli, _ := fixtureCLI(t, filepath.Join(home, "Applications"), "1.151.1", fakeShell(t)+`printf 'invoked\n' >> "$FIXTURE_LOG"
printf 'test.extra@1.0.0\n'
`)
			root := filepath.Join(home, ".vscode", "extensions")
			write(t, filepath.Join(root, "extensions.json"), `[{"identifier":{"id":"test.extra"},"version":"1.0.0"}]`, 0600)
			m := manifest{EditorVersion: "1.151.1", Extensions: []extension{}}
			args := []string{"plan", jsonText(t, m), "--cli", cli, "--user", currentUser(t)}
			var out bytes.Buffer
			// Take the approval under the normal default profile before introducing drift.
			if err := Run(args, strings.NewReader(""), &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			approved := out.String()
			if err := os.Remove(log); err != nil {
				t.Fatal(err)
			}
			redirected := filepath.Join(home, "other-profile")
			sentinel := filepath.Join(redirected, "extensions", "sentinel")
			write(t, sentinel, "untouched", 0600)
			t.Setenv(variable, redirected)
			for _, mode := range []string{"plan", "doctor", "apply"} {
				args[0] = mode
				out.Reset()
				err := Run(args, strings.NewReader(approved), &out, io.Discard)
				if err == nil || !strings.Contains(err.Error(), variable) || strings.Contains(err.Error(), redirected) || out.Len() != 0 {
					t.Errorf("%s did not reject %s safely: error=%v output=%q", mode, variable, err, out.String())
				}
			}
			// Even the absent-editor fallback must not report another scope as managed.
			args[0], args[3] = "plan", filepath.Join(home, "missing-code")
			if err := Run(args, strings.NewReader(""), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), variable) {
				t.Errorf("fallback accepted %s: %v", variable, err)
			}
			if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("redirected context reached CLI: %v", err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "untouched" {
				t.Fatalf("redirected profile changed: %q, %v", data, err)
			}
		})
	}
}

func TestRunRejectsSiblingPortableDataAfterPreview(t *testing.T) {
	clearProfileOverrides(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("VSCODE_PORTABLE", "")
	apps := filepath.Join(home, "Applications")
	log := filepath.Join(home, "cli-log")
	t.Setenv("FIXTURE_LOG", log)
	binary, _ := fixtureCLI(t, apps, "1.151.1", fakeShell(t)+`printf 'invoked\n' >> "$FIXTURE_LOG"
printf 'test.extra@1.0.0\n'
`)
	cli := filepath.Join(home, "brew-code")
	if err := os.Symlink(binary, cli); err != nil {
		t.Fatal(err)
	}
	m := manifest{EditorVersion: "1.151.1", Extensions: []extension{}}
	args := []string{"plan", jsonText(t, m), "--cli", cli, "--user", currentUser(t)}
	var out bytes.Buffer
	if err := Run(args, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	approved := out.String()
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(apps, "code-portable-data", "extensions", "sentinel")
	write(t, sentinel, "untouched", 0600)
	for _, mode := range []string{"plan", "doctor", "apply"} {
		args[0] = mode
		out.Reset()
		err := Run(args, strings.NewReader(approved), &out, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "code-portable-data") || out.Len() != 0 {
			t.Errorf("%s accepted sibling portable data: error=%v output=%q", mode, err, out.String())
		}
	}
	// A cache-only fallback still knows the bundle's portable directory
	// when its CLI exists but cannot be executed.
	if err := os.Chmod(binary, 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"plan", "doctor"} {
		args[0] = mode
		if err := Run(args, strings.NewReader(""), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "code-portable-data") {
			t.Errorf("%s fallback accepted portable data: %v", mode, err)
		}
	}
	if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("portable context reached CLI: %v", err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "untouched" {
		t.Fatalf("portable profile changed: %q, %v", data, err)
	}
}

func TestApplyRechecksProfileBeforeMutation(t *testing.T) {
	clearProfileOverrides(t)
	home := t.TempDir()
	cli, _ := fixtureCLI(t, filepath.Join(home, "Applications"), "1.151.1", "")
	wanted := mustWanted(t)
	before := map[string]string{"test.keep": "1.0.0", "test.extra": "1.0.0"}
	r := runner{cli: cli, root: filepath.Join(home, ".vscode", "extensions"), out: io.Discard, stderr: io.Discard,
		list: func() (map[string]string, error) { return before, nil },
		verify: func(map[string]extension) error {
			// A portable directory appears after approval and inventory verification.
			return os.Mkdir(filepath.Join(home, "Applications", "code-portable-data"), 0700)
		},
		mutate: func(...string) error {
			t.Error("CLI mutated after profile drift")
			return errors.New("unexpected mutation")
		},
	}
	if err := r.apply(wanted, approval(t, wanted, before), "1.151.1"); err == nil || !strings.Contains(err.Error(), "code-portable-data") {
		t.Fatalf("profile drift not rejected: %v", err)
	}
}

func TestMissingCLIProfileContext(t *testing.T) {
	clearProfileOverrides(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	apps := filepath.Join(home, "Applications")
	binary, _ := fixtureCLI(t, apps, "1.151.1", "")
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "brew-code")
	if err := os.Symlink(binary, link); err != nil {
		t.Fatal(err)
	}
	// The bundle is known even if the CLI has disappeared, and the
	// portable directory has no relationship to whether code is executable.
	portable := filepath.Join(apps, "code-portable-data")
	write(t, filepath.Join(portable, "extensions", "sentinel"), "untouched", 0600)
	m := manifest{EditorVersion: "1.151.1", Extensions: []extension{}}
	for _, tc := range []struct{ name, cli, wantError string }{
		{"missing bundle CLI", binary, "code-portable-data"},
		{"dangling Homebrew symlink", link, "Cannot verify VS Code default profile"},
		{"first activation", filepath.Join(home, "absent-code"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"plan", "doctor"} {
				var out bytes.Buffer
				err := Run([]string{mode, jsonText(t, m), "--cli", tc.cli, "--user", currentUser(t)}, strings.NewReader(""), &out, io.Discard)
				if tc.wantError == "" {
					if err != nil || out.Len() == 0 {
						t.Errorf("%s first activation: %v, %q", mode, err, out.String())
					}
				} else if err == nil || !strings.Contains(err.Error(), tc.wantError) || out.Len() != 0 {
					t.Errorf("%s accepted unsafe missing CLI: %v, %q", mode, err, out.String())
				}
			}
		})
	}
}

func TestRejectsUnmanagedProduct(t *testing.T) {
	clearProfileOverrides(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	cli, _ := fixtureCLI(t, filepath.Join(home, "Applications"), "1.151.1", fakeShell(t)+`printf 'test.extra@1.0.0\n'`)
	product := filepath.Join(filepath.Dir(filepath.Dir(cli)), "product.json")
	m := manifest{EditorVersion: "1.151.1", Extensions: []extension{}}
	const stable = `{"nameShort":"Code","applicationName":"code","quality":"stable","darwinBundleIdentifier":"com.microsoft.VSCode","dataFolderName":".vscode","portable":"code-portable-data"}`
	write(t, product, stable, 0600)
	args := []string{"plan", jsonText(t, m), "--cli", cli, "--user", currentUser(t)}
	var approved bytes.Buffer
	if err := Run(args, strings.NewReader(""), &approved, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{strings.Replace(stable, `".vscode"`, `".vscode-other"`, 1), strings.Replace(stable, `"code-portable-data"`, `"custom-portable"`, 1), strings.Replace(stable, `"stable"`, `"insider"`, 1), strings.Replace(stable, `"com.microsoft.VSCode"`, `"example.other"`, 1), `{}`} {
		write(t, product, body, 0600)
		for _, mode := range []string{"plan", "doctor", "apply"} {
			args[0] = mode
			var out bytes.Buffer
			err := Run(args, strings.NewReader(approved.String()), &out, io.Discard)
			if err == nil || !strings.Contains(err.Error(), "product") || out.Len() != 0 {
				t.Errorf("%s accepted unmanaged product: %v, %q", mode, err, out.String())
			}
		}
	}
}
