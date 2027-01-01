package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandOptions(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want commandOptions
	}{
		{nil, commandOptions{repo: "."}},
		{[]string{"tui"}, commandOptions{repo: "."}},
		{[]string{"doctor"}, commandOptions{repo: ".", action: "doctor"}},
		{[]string{"--repo", "/tmp/example", "restore", "--backup", "macbook"},
			commandOptions{repo: "/tmp/example", action: "restore", backup: "macbook"}},
		{[]string{"--action", "verify", "--backup", "macbook"},
			commandOptions{repo: ".", action: "verify", backup: "macbook", menu: true}},
		{[]string{"check", "--repo", "/tmp/example"}, commandOptions{repo: "/tmp/example", action: "check"}},
		{[]string{"--help"}, commandOptions{repo: ".", help: true}},
	} {
		var output bytes.Buffer
		if got, err := parseCommand(tc.args, &output); err != nil || got != tc.want {
			t.Fatalf("parse %q = %+v, %v; want %+v", tc.args, got, err, tc.want)
		}
	}
	for _, args := range [][]string{
		{"doctor", "switch"}, {"bogus"}, {"--action", "doctor", "switch"},
		{"doctor", "--backup", "macbook"}, {"--action", "bogus"},
		{"--repo"}, {"--action", "lint"},
	} {
		if _, err := parseCommand(args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted unexpected arguments %q", args)
		}
	}
}

// Use only disposable repositories, a local bare remote, and isolated Git
// settings. No real account, keys, credential helper, or network is consulted.
func syncFixture(t *testing.T) (local, upstream string) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(key, "Fixture")
	}
	for _, key := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(key, "fixture@example.invalid")
	}
	remote := filepath.Join(tmp, "remote.git")
	upstream = filepath.Join(tmp, "upstream")
	local = filepath.Join(tmp, "local")
	gitFixture(t, tmp, "init", "--bare", "--initial-branch=main", remote)
	gitFixture(t, tmp, "init", "--initial-branch=main", upstream)
	putFixture(t, upstream, ".gitignore", "ignored.txt\n")
	putFixture(t, upstream, "tracked", "original\n")
	gitFixture(t, upstream, "add", ".")
	gitFixture(t, upstream, "commit", "-m", "initial")
	gitFixture(t, upstream, "remote", "add", "origin", remote)
	gitFixture(t, upstream, "push", "-u", "origin", "main")
	gitFixture(t, tmp, "clone", "--branch", "main", remote, local)
	return local, upstream
}

func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func putFixture(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func advanceFixture(t *testing.T, upstream, name string) {
	t.Helper()
	putFixture(t, upstream, name, "upstream\n")
	gitFixture(t, upstream, "add", "-f", name)
	gitFixture(t, upstream, "commit", "-m", "upstream change")
	gitFixture(t, upstream, "push")
}

func TestGuardedGitSync(t *testing.T) {
	for _, tc := range []struct {
		name        string
		prepare     func(*testing.T, string, string)
		advance     string
		warning     string
		outcome     syncOutcome
		collision   string
		fastForward bool
	}{
		{name: "fast-forward", advance: "tracked", fastForward: true},
		{name: "dirty-tracked", outcome: syncSkipped, advance: "tracked", warning: "tracked files are modified", collision: "tracked",
			prepare: func(t *testing.T, local, _ string) { putFixture(t, local, "tracked", "local private content\n") }},
		{name: "ignored-collision", outcome: syncFailed, advance: "ignored.txt", warning: "cannot fast-forward", collision: "ignored.txt",
			prepare: func(t *testing.T, local, _ string) { putFixture(t, local, "ignored.txt", "local private content\n") }},
		{name: "untracked-collision", outcome: syncFailed, advance: "untracked", warning: "cannot fast-forward", collision: "untracked",
			prepare: func(t *testing.T, local, _ string) { putFixture(t, local, "untracked", "local private content\n") }},
		{name: "diverged", outcome: syncSkipped, advance: "tracked", warning: "diverge",
			prepare: func(t *testing.T, local, _ string) {
				putFixture(t, local, "local", "local\n")
				gitFixture(t, local, "add", "local")
				gitFixture(t, local, "commit", "-m", "local commit")
			}},
		{name: "ahead", outcome: syncSkipped, warning: "ahead", prepare: func(t *testing.T, local, _ string) {
			putFixture(t, local, "local", "local\n")
			gitFixture(t, local, "add", "local")
			gitFixture(t, local, "commit", "-m", "local commit")
		}},
		{name: "deleted-upstream", outcome: syncFailed, warning: "cannot compare", prepare: func(t *testing.T, local, upstream string) {
			remote := gitFixture(t, local, "remote", "get-url", "origin")
			gitFixture(t, remote, "config", "receive.denyDeleteCurrent", "ignore")
			gitFixture(t, upstream, "push", "origin", "--delete", "main")
		}},
		{name: "missing-upstream", outcome: syncSkipped, advance: "tracked", warning: "no upstream branch",
			prepare: func(t *testing.T, local, _ string) { gitFixture(t, local, "branch", "--unset-upstream") }},
		{name: "unreachable-origin", outcome: syncFailed, advance: "tracked", warning: "cannot fetch upstream",
			prepare: func(t *testing.T, local, _ string) {
				gitFixture(t, local, "remote", "set-url", "origin", filepath.Join(local, "missing"))
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, upstream := syncFixture(t)
			if tc.prepare != nil {
				tc.prepare(t, local, upstream)
			}
			before := gitFixture(t, local, "rev-parse", "HEAD")
			if tc.advance != "" {
				advanceFixture(t, upstream, tc.advance)
			}
			var out, stderr bytes.Buffer
			r := systemRunner{root: local, env: os.Environ(), out: &out, stderr: &stderr}
			err := r.action("sync")
			if tc.fastForward {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.warning) || !strings.Contains(err.Error(), "sync "+string(tc.outcome)) {
				t.Fatalf("incorrect explicit sync result: %v", err)
			}
			after := gitFixture(t, local, "rev-parse", "HEAD")
			if tc.fastForward {
				if after == before || after != gitFixture(t, upstream, "rev-parse", "HEAD") {
					t.Fatal("fast-forward failed")
				}
				if !strings.Contains(out.String(), "upstream change") || !strings.Contains(out.String(), "synchronized") || stderr.Len() != 0 {
					t.Fatalf("unexpected sync output: %s, %s", out.String(), stderr.String())
				}
				out.Reset()
				if err := r.action("sync"); err != nil || !strings.Contains(out.String(), "up to date") || stderr.Len() != 0 {
					t.Fatalf("up-to-date result missing: %s %s %v", out.String(), stderr.String(), err)
				}
			} else if after != before {
				t.Fatalf("unsafe or unexpected outcome: %s; %s; %s", before, after, stderr.String())
			}
			if tc.collision != "" {
				got, err := os.ReadFile(filepath.Join(local, tc.collision))
				if err != nil || string(got) != "local private content\n" {
					t.Fatal("local file was overwritten")
				}
			}
		})
	}
}

func TestBuildDiffAndSwitchDispatcher(t *testing.T) {
	local, upstream := syncFixture(t)
	var out, stderr bytes.Buffer
	r := systemRunner{root: local, env: os.Environ(), out: &out, stderr: &stderr,
		rebuild: func(root, mode string, env []string, in io.Reader, out, stderr io.Writer) error {
			fmt.Fprintf(out, "rebuild %s\n", mode)
			return nil
		}}
	for _, action := range []string{"build", "diff", "switch"} {
		advanceFixture(t, upstream, "tracked-"+action)
		before := gitFixture(t, local, "rev-parse", "HEAD")
		out.Reset()
		if err := r.action(action); err != nil {
			t.Fatal(err)
		}
		after := gitFixture(t, local, "rev-parse", "HEAD")
		if action == "switch" && before != after {
			t.Fatal("switch dispatcher must leave sync to immutable preview implementation")
		}
		if action != "switch" && before == after {
			t.Fatal("build/diff must sync first")
		}
		if !strings.Contains(out.String(), "rebuild "+action) {
			t.Fatalf("wrong rebuild call: %s", out.String())
		}
	}
}

func TestSharedSwitchGuard(t *testing.T) {
	for _, tc := range []struct {
		name, platform string
		markerErr      error
		wantError      string
	}{
		{"nixos", "linux", nil, "use the private NixOS host flake"},
		{"unknown-linux", "linux", os.ErrPermission, "refusing standalone activation"},
		{"standalone-linux", "linux", os.ErrNotExist, ""},
		{"darwin", "darwin", nil, ""},
	} {
		for _, menu := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/menu=%t", tc.name, menu), func(t *testing.T) {
				root := t.TempDir()
				var out bytes.Buffer
				c := console{bufio.NewReader(strings.NewReader("y\n")), &out}
				rebuildCalled := false
				markerChecked := false
				err := systemActionWithRebuild(root, "switch", c, menu,
					func(root, mode string, env []string, in io.Reader, out, stderr io.Writer) error {
						rebuildCalled = true
						if mode != "switch" {
							t.Fatalf("unexpected action %s", mode)
						}
						return nil
					}, func() error {
						return guardStandaloneSwitch(tc.platform, func(path string) (os.FileInfo, error) {
							if path != "/etc/NIXOS" {
								t.Fatalf("unexpected marker path %s", path)
							}
							markerChecked = true
							return nil, tc.markerErr
						})
					})
				if tc.wantError != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantError) || rebuildCalled || out.Len() != 0 {
						t.Fatalf("guard did not refuse before confirmation/rebuild: %v, %t, %q", err, rebuildCalled, out.String())
					}
				} else if err != nil || !rebuildCalled {
					t.Fatalf("supported platform blocked: %v", err)
				}
				if markerChecked != (tc.platform == "linux") {
					t.Fatal("marker checked on unexpected platform")
				}
			})
		}
	}
}

func TestMenuDoesNotInheritCleanupFlags(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"DOTFILES_CONFIRM_ZAP", "DOTFILES_CONFIRM_SETAPP_CLEANUP", "DOTFILES_CONFIRM_VSCODE_CLEANUP"} {
		t.Setenv(key, "1")
	}
	run := func(menu bool, input string) (string, error) {
		var out bytes.Buffer
		c := console{bufio.NewReader(strings.NewReader(input)), &out}
		err := systemActionWithRebuild(root, "switch", c, menu,
			func(root, mode string, env []string, in io.Reader, out, stderr io.Writer) error {
				values := map[string]string{}
				for _, item := range env {
					key, value, _ := strings.Cut(item, "=")
					values[key] = value
				}
				fmt.Fprintf(out, "%s,%s,%s\n", values["DOTFILES_CONFIRM_ZAP"], values["DOTFILES_CONFIRM_SETAPP_CLEANUP"], values["DOTFILES_CONFIRM_VSCODE_CLEANUP"])
				return nil
			}, func() error { return nil })
		return out.String(), err
	}
	// Even with no input, the menu must reach rebuild without an early
	// prompt: only the rebuild's post-preview confirmation can approve.
	for _, input := range []string{"", "n\n", "y\n"} {
		if out, err := run(true, input); err != nil || out != ",,\n" {
			t.Fatalf("menu prompted before rebuild or forwarded approval environment: %q, %v", out, err)
		}
	}
	if out, err := run(false, ""); err != nil || out != "1,1,1\n" {
		t.Fatalf("direct CLI should preserve explicit unattended approval variables: %q, %v", out, err)
	}
}

func TestLockedInputs(t *testing.T) {
	raw := []byte(`{"locks":{"root":"root","nodes":{"root":{"inputs":{"flake-parts":"flake-parts_2","git-hooks":"git-hooks_2","mcp-nixos":"mcp-nixos_2","nixpkgs":"nixpkgs_2","private":"private"}},"flake-parts_2":{"locked":{"rev":"123456789","lastModified":1700000000}},"git-hooks_2":{"locked":{"rev":"456789abc","lastModified":1700000000}},"mcp-nixos_2":{"locked":{"rev":"e100dba6e","lastModified":1700000000}},"nixpkgs_2":{"locked":{"rev":"abcdef012","lastModified":1700000000}},"brew-src":{"locked":{"rev":"fedcba098","lastModified":1700000000}},"private":{"locked":{"rev":"private-data","lastModified":1700000000}}}}}`)
	var out bytes.Buffer
	if err := printInputs(&out, raw); err != nil {
		t.Fatal(err)
	}
	want := "brew-src: fedcba0 2023-11-14T22:13:20Z\nflake-parts: 1234567 2023-11-14T22:13:20Z\ngit-hooks: 456789a 2023-11-14T22:13:20Z\nmcp-nixos: e100dba 2023-11-14T22:13:20Z\nnixpkgs: abcdef0 2023-11-14T22:13:20Z\n"
	if out.String() != want {
		t.Errorf("pin listing mismatch: got %q; want %q", out.String(), want)
	}
	if err := printInputs(&out, []byte(`{}`)); err == nil {
		t.Fatal("missing lock root accepted")
	}
}

func TestBuildDiffSkipUnverifiableSync(t *testing.T) {
	local, _ := syncFixture(t)
	gitFixture(t, local, "branch", "--unset-upstream")
	for _, action := range []string{"build", "diff"} {
		var out, stderr bytes.Buffer
		called := false
		r := systemRunner{root: local, env: os.Environ(), out: &out, stderr: &stderr,
			rebuild: func(root, mode string, env []string, in io.Reader, out, stderr io.Writer) error {
				called = true
				return nil
			}}
		if err := r.action(action); err != nil || !called || !strings.Contains(stderr.String(), "evaluating the local tree") {
			t.Fatalf("%s did not continue after a skipped sync: %v, %t, %s", action, err, called, stderr.String())
		}
	}
}

func TestCommandParity(t *testing.T) {
	var help bytes.Buffer
	usage(&help)
	for _, section := range sections {
		for _, item := range section.entries {
			for _, args := range [][]string{{item.action}, {"--action", item.action}} {
				if _, err := parseCommand(args, io.Discard); err != nil {
					t.Fatalf("listed menu action %q is not dispatchable: %v", args, err)
				}
			}
			if !strings.Contains(help.String(), item.action) {
				t.Errorf("help omits menu command %s", item.action)
			}
		}
	}
	for _, name := range []string{"fmt", "lint", "eval", "eval-nixos", "backup", "shell"} {
		if _, err := parseCommand([]string{name}, io.Discard); err != nil || !isSystemAction(name) {
			t.Fatalf("CLI-only command missing dispatcher: %s (%v)", name, err)
		}
		if _, err := parseCommand([]string{"--action", name}, io.Discard); err == nil {
			t.Errorf("CLI-only command accepted in menu: %s", name)
		}
		if !strings.Contains(help.String(), name) {
			t.Errorf("help omits CLI-only command %s", name)
		}
	}
}
