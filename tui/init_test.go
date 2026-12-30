package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func initTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("DOTFILES_PERSONAL_FILE", "")
	// Keep only the identity commands needed by the first-run route.
	bin := t.TempDir()
	for _, name := range []string{"id", "scutil"} {
		if name == "scutil" && runtime.GOOS != "darwin" {
			continue
		}
		source, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(source, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	return home
}

func TestInitFreshConfiguration(t *testing.T) {
	root := testRepo(t)
	home := initTestHome(t)
	var out bytes.Buffer
	opts, err := parseCommand([]string{"init"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if err := runActionMode(root, opts.action, opts.backup, console{bufio.NewReader(strings.NewReader("")), &out}, opts.menu); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".config", "nix-dotfiles", "personal.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("expected a mode-0600 file", err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), canonical) || !strings.Contains(out.String(), "not activatable") {
		t.Fatal("missing instructions for manual editing and activation guard")
	}
	if _, err := validatePersonal(root, data, false); err == nil {
		t.Fatal("unreviewed configuration was accepted")
	}
	var obj struct {
		Profile  string
		Git      map[string]string
		SSHHosts map[string]string
		Homebrew struct {
			Casks      []string
			SetappApps []string
			MasApps    map[string]int
		}
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Profile != "example" || obj.Git["name"] != "" || obj.Git["email"] != "" || len(obj.SSHHosts) != 0 ||
		obj.Homebrew.SetappApps == nil || len(obj.Homebrew.SetappApps) != 0 || obj.Homebrew.MasApps == nil || len(obj.Homebrew.MasApps) != 0 {
		t.Fatal("template contains placeholder identities or apps instead of explicit empty choices")
	}
	want := []string{}
	if runtime.GOOS == "darwin" {
		want = []string{"setapp", "visual-studio-code"}
	}
	if obj.Homebrew.Casks == nil || strings.Join(obj.Homebrew.Casks, ",") != strings.Join(want, ",") {
		t.Fatal("unexpected platform app inventory")
	}
}

func TestInitRefusesUnsafeDestination(t *testing.T) {
	root := testRepo(t)
	for _, kind := range []string{"existing", "symlink", "dangling", "checkout", "checkout-ancestor", "writable-parent"} {
		t.Run(kind, func(t *testing.T) {
			home := initTestHome(t)
			path := filepath.Join(home, "personal.json")
			target := filepath.Join(home, "original")
			sentinel := []byte("unchanged")
			switch kind {
			case "existing":
				if err := os.WriteFile(path, sentinel, 0600); err != nil {
					t.Fatal(err)
				}
				target = path
			case "symlink":
				if err := os.WriteFile(target, sentinel, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "dangling":
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "checkout":
				path = filepath.Join(root, "first-run-test", "personal.json")
			case "checkout-ancestor":
				if err := os.Symlink(root, filepath.Join(home, "redirect")); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(home, "redirect", "first-run-test", "personal.json")
			case "writable-parent":
				if err := os.Chmod(home, 0777); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(home, "new", "personal.json")
			}
			t.Setenv("DOTFILES_PERSONAL_FILE", path)
			var out bytes.Buffer
			if err := runActionMode(root, "init", "", console{bufio.NewReader(strings.NewReader("")), &out}, false); err == nil {
				t.Fatal("unsafe or existing destination accepted")
			}
			switch kind {
			case "existing", "symlink":
				got, err := os.ReadFile(target)
				if err != nil || !bytes.Equal(got, sentinel) {
					t.Fatal("original changed")
				}
			case "dangling":
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatal("symlink target created")
				}
			default:
				if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
					t.Fatal("unsafe parent created", err)
				}
			}
		})
	}
}

func TestInitMenuRoute(t *testing.T) {
	if !allowed("init") {
		t.Fatal("missing interactive init action")
	}
}

func TestInitPlatformInventories(t *testing.T) {
	for _, tc := range []struct {
		system string
		want   string
	}{
		{"Darwin", "setapp,visual-studio-code"},
		{"Linux", ""},
	} {
		t.Run(tc.system, func(t *testing.T) {
			data, err := initialPersonal("fixture-user", "fixture-host", tc.system)
			if err != nil {
				t.Fatal(err)
			}
			var obj struct {
				Username string
				Hostname string
				Homebrew struct {
					Casks      []string
					SetappApps []string
					MasApps    map[string]int
				}
			}
			if err := json.Unmarshal(data, &obj); err != nil {
				t.Fatal(err)
			}
			if obj.Username != "fixture-user" || obj.Hostname != "fixture-host" ||
				obj.Homebrew.Casks == nil || strings.Join(obj.Homebrew.Casks, ",") != tc.want ||
				obj.Homebrew.SetappApps == nil || len(obj.Homebrew.SetappApps) != 0 ||
				obj.Homebrew.MasApps == nil || len(obj.Homebrew.MasApps) != 0 {
				t.Fatal("invalid machine defaults")
			}
		})
	}
}

// A normal edit must still use the existing private draft, validation and
// confirmation path rather than silently recreating a configuration.
func TestOrdinaryEditAfterInitRoute(t *testing.T) {
	root := testRepo(t)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	home := initTestHome(t)
	data := fixture(t, root)
	path := filepath.Join(home, "personal.json")
	t.Setenv("DOTFILES_PERSONAL_FILE", path)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	replacement := bytes.Replace(data, []byte("Fictional Private Name"), []byte("Synthetic Edited Identity"), 1)
	if bytes.Equal(data, replacement) {
		t.Fatal("invalid fixture")
	}
	t.Setenv("TEST_EDIT_DRAFT", string(replacement))
	// The external editor is not under test. Emulate a local edit without
	// installing it or opening a person's configured editor/session.
	nvim := filepath.Join(os.Getenv("PATH"), "nvim")
	script := "#!" + sh + "\nfor arg do last=$arg; done\nprintf '%s' \"$TEST_EDIT_DRAFT\" > \"$last\"\n"
	if err := os.WriteFile(nvim, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	run := func(action, input string) error {
		return runActionMode(root, action, "", console{bufio.NewReader(strings.NewReader(input)), &out}, false)
	}
	if err := run("init", ""); err == nil {
		t.Fatal("init unexpectedly replaced an existing configuration")
	}
	if err := run("edit", "n\n"); err == nil {
		t.Fatal("edit unexpectedly bypassed confirmation")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("original changed after refusing save", err)
	}
	if err := run("edit", "y\n"); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(got, replacement) {
		t.Fatal("validated edit did not save", err)
	}
}

// A subprocess can replace an ancestor after personalPath preflight. The
// initial implementation followed a substituted symlink when opening it.
func TestInitRejectsDirectoryChangedDuringIdentity(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	mv, err := exec.LookPath("mv")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := exec.LookPath("ln")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	home := filepath.Join(base, "home")
	for _, p := range []string{root, filepath.Join(root, "inner"), filepath.Join(home, "inner")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	initTestHome(t)
	t.Setenv("DOTFILES_PERSONAL_FILE", filepath.Join(home, "inner", "personal.json"))
	t.Setenv("INIT_TEST_HOME", home)
	t.Setenv("INIT_TEST_REPO", root)
	bin := os.Getenv("PATH")
	if err := os.Remove(filepath.Join(bin, "id")); err != nil {
		t.Fatal(err)
	}
	script := "#!" + sh + "\nset -e\n" + mv + " \"$INIT_TEST_HOME\" \"$INIT_TEST_HOME-old\"\n" + ln + " -s \"$INIT_TEST_REPO\" \"$INIT_TEST_HOME\"\nprintf 'fixture-user\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "id"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runActionMode(root, "init", "", console{bufio.NewReader(strings.NewReader("")), &out}, false); err == nil {
		t.Fatal("changed directory accepted")
	}
	if _, err := os.Lstat(filepath.Join(root, "inner", "personal.json")); !os.IsNotExist(err) {
		t.Fatal("created a draft inside the checkout")
	}
}

// An existing stable alias is canonicalized before traversal; this also
// covers the usual macOS /var and /tmp aliases in a disposable directory.
func TestInitStableDirectoryAlias(t *testing.T) {
	root := testRepo(t)
	home := initTestHome(t)
	actual := t.TempDir()
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(actual, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOTFILES_PERSONAL_FILE", filepath.Join(alias, "new", "personal.json"))
	var out bytes.Buffer
	if err := runActionMode(root, "init", "", console{bufio.NewReader(strings.NewReader("")), &out}, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(actual, "new", "personal.json")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("expected owner-only file in canonical directory", err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.Contains(out.String(), canonical) {
		t.Fatal("expected canonical path in instructions", err)
	}
}
