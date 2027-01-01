package rebuild

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type fakeExit int

func (e fakeExit) Error() string { return fmt.Sprintf("exit status %d", e) }
func (e fakeExit) ExitCode() int { return int(e) }

const storeFixture = "/nix/store/fictitious-public-source"
const brewFixture = "/fixture/brew"
const brewOutput = "Would uninstall casks:\nremove-me\nRun `brew bundle cleanup --force` with the same options to make these changes."
const brewPinnedOutput = "Would untap:\nremove/me\nRun `brew bundle cleanup --force` to make these changes."
const cleanSetapp = `{"ready":true,"install":[],"remove":[]}`
const cleanVSCode = `{"installed":{},"install":[],"remove":[]}`

type brewFixtureOutput struct {
	status int
	output string
}

type fixture struct {
	failPlanRemoval   bool
	t                 *testing.T
	r                 runner
	plan              string
	source            string
	system            string
	arch              string
	layout            string
	activationCleanup string
	postLayout        string
	postBrew          *brewFixtureOutput
	brewStatus        int
	brewOutput        string
	setappPlan        string
	vscodePlan        string
	failAt            string
	calls             []string
	out, stderr       bytes.Buffer
	lockFile          os.FileInfo
	brewfile          string
}

func makeFixture(t *testing.T) *fixture {
	root := t.TempDir()
	f := &fixture{t: t, plan: filepath.Join(root, "dotfiles-preview"), source: storeFixture,
		system: "Darwin", arch: "arm64", layout: "managed", activationCleanup: "none", postLayout: "managed", brewStatus: 1, brewOutput: brewOutput,
		setappPlan: cleanSetapp, vscodePlan: cleanVSCode}
	lock := filepath.Join(root, "fixture.lock")
	if err := os.WriteFile(lock, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	f.lockFile, err = os.Stat(lock)
	if err != nil {
		t.Fatal(err)
	}
	f.r = runner{
		root: root, env: []string{"HOMEBREW_NO_ASK=1", "HOMEBREW_BUNDLE_FORCE=1", "HOMEBREW_NO_AUTO_UPDATE=0", "HOMEBREW_NO_ANALYTICS=0", "HOMEBREW_BUNDLE_CLEANUP_NO_CASK=1", "HOMEBREW_NO_AUTOREMOVE=0", "EXAMPLE=ok"},
		in: strings.NewReader("y\n"), out: &f.out, stderr: &f.stderr, tty: func(io.Reader) bool { return false },
		stat: func(path string) (os.FileInfo, error) {
			if path != f.source+"/flake.lock" {
				return nil, os.ErrNotExist
			}
			return f.lockFile, nil
		},
		readFile: func(path string) ([]byte, error) {
			if path != f.source+"/identity.json" {
				return nil, os.ErrNotExist
			}
			return []byte(`{"username":"fixture-user","hostname":"fixture-host"}`), nil
		},
	}
	f.r.execute = f.execute
	return f
}

func (f *fixture) tag(label string) error {
	f.calls = append(f.calls, label)
	if f.failAt == label {
		return fakeExit(2)
	}
	return nil
}

func (f *fixture) execute(c command) error {
	t := f.t
	if c.name == "git" {
		if !reflect.DeepEqual(c.args, []string{"rev-parse", "--git-path", "dotfiles-preview"}) {
			t.Fatalf("unexpected git args %q", c.args)
		}
		fmt.Fprintln(c.out, "dotfiles-preview")
		return nil
	}
	if c.name == "just" {
		if !reflect.DeepEqual(c.args, []string{"sync"}) {
			t.Fatalf("unexpected just args %q", c.args)
		}
		return f.tag("sync")
	}
	if c.name == "uname" {
		if reflect.DeepEqual(c.args, []string{"-s"}) {
			fmt.Fprintln(c.out, f.system)
		} else if reflect.DeepEqual(c.args, []string{"-m"}) {
			fmt.Fprintln(c.out, f.arch)
		} else {
			t.Fatalf("unexpected uname args %q", c.args)
		}
		return nil
	}
	if c.name == "bash" {
		switch {
		case reflect.DeepEqual(c.args, []string{filepath.Join(f.r.root, "scripts", "personal-source.sh")}):
			if err := f.tag("source"); err != nil {
				return err
			}
			fmt.Fprintln(c.out, f.source)
			return nil
		case reflect.DeepEqual(c.args, []string{f.source + "/nix/activation/check-homebrew-prefix.sh", brewFixture}):
			if err := f.tag("prefix"); err != nil {
				return err
			}
			fmt.Fprintln(c.out, f.layout)
			return nil
		case reflect.DeepEqual(c.args, []string{f.source + "/nix/activation/prepare-homebrew-taps.sh", "preview", brewFixture}):
			return f.tag("taps")
		}
		t.Fatalf("unexpected bash args %q", c.args)
	}
	if c.name == brewFixture+"/bin/brew" {
		if c.in != nil {
			t.Fatal("Brew operation attached stdin")
		}
		if len(c.args) < 3 || c.args[0] != "bundle" || !strings.HasPrefix(c.args[2], "--file=") {
			t.Fatalf("unexpected Brew args: %q", c.args)
		}
		for _, bad := range []string{"HOMEBREW_NO_ASK=1", "HOMEBREW_BUNDLE_FORCE=1", "HOMEBREW_NO_AUTO_UPDATE=0",
			"HOMEBREW_NO_ANALYTICS=0", "HOMEBREW_BUNDLE_CLEANUP_NO_CASK=1", "HOMEBREW_NO_AUTOREMOVE=0"} {
			if slices.Contains(c.env, bad) {
				t.Fatalf("inherited Brew setting retained: %s", bad)
			}
		}
		for _, must := range []string{"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1",
			"HOMEBREW_NO_AUTOREMOVE=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "EXAMPLE=ok"} {
			if !slices.Contains(c.env, must) {
				t.Fatalf("missing env %s", must)
			}
		}
		f.brewfile = strings.TrimPrefix(c.args[2], "--file=")
		if raw, err := os.ReadFile(f.brewfile); err != nil || string(raw) != "cask \"keepme\"\n" {
			t.Fatalf("Brew file differs: %q %v", raw, err)
		}
		if c.args[1] == "check" {
			if !reflect.DeepEqual(c.args[3:], []string{"--no-upgrade"}) {
				t.Fatalf("unexpected Brew check flags: %q", c.args)
			}
			return f.tag("brew-check")
		}
		if c.args[1] != "cleanup" {
			t.Fatalf("unexpected Brew subcommand %q", c.args)
		}
		want := []string{"--formula", "--cask", "--tap", "--mas"}
		if slices.Contains(c.args, "--force") {
			want = append(want, "--force", "--zap")
			if !reflect.DeepEqual(c.args[3:], want) ||
				!slices.Contains(f.calls, "nh-switch") || !slices.Contains(f.calls, "brew-check") ||
				!slices.Contains(f.calls, "brew-preview") {
				t.Fatalf("unsafe Brew cleanup: %q, prior calls %v", c.args, f.calls)
			}
			return f.tag("brew-cleanup")
		}
		if !reflect.DeepEqual(c.args[3:], want) || c.out == c.stderr || c.out == f.r.out {
			t.Fatalf("unexpected Brew preview: %q", c.args)
		}
		if err := f.tag("brew-preview"); err != nil {
			return err
		}
		fmt.Fprintln(c.out, f.brewOutput)
		if f.brewStatus != 0 {
			return fakeExit(f.brewStatus)
		}
		return nil
	}
	if c.name != "nix" || len(c.args) == 0 {
		t.Fatalf("unexpected command: %s %q", c.name, c.args)
	}
	ref := "path:" + f.source
	if c.args[0] == "eval" {
		if len(c.args) != 4 || c.args[1] != "--no-update-lock-file" || !strings.HasPrefix(c.args[3], ref+"#darwinConfigurations.fixture-host.config.") {
			t.Fatalf("unlocked eval: %q", c.args)
		}
		switch strings.TrimPrefix(c.args[3], ref+"#darwinConfigurations.fixture-host.config.") {
		case "homebrew.brewfile":
			fmt.Fprintln(c.out, "cask \"keepme\"")
		case "homebrew.prefix":
			fmt.Fprint(c.out, brewFixture)
		case "homebrew.onActivation.cleanup":
			fmt.Fprint(c.out, f.activationCleanup)
		case "homebrew.setappApps":
			fmt.Fprint(c.out, `["Keep"]`)
		case "home-manager.users.fixture-user.home.file.\".config/vscode/nix4vscode-extensions.json\".text":
			fmt.Fprint(c.out, `{"extensions":[],"editorVersion":"1.151.1"}`)
		default:
			t.Fatalf("unexpected eval %q", c.args)
		}
		return nil
	}
	if len(c.args) > 4 && c.args[0] == "run" && c.args[2] == "--inputs-from" {
		// nh receives the exact immutable flake reference twice, plus
		// the proper host selector and no-update-lock-file flags.
		if len(c.args) < 12 {
			t.Fatalf("short nh invocation %q", c.args)
		}
		target, selector := "darwin", []string{"-H", "fixture-host"}
		if f.system == "Linux" {
			target, selector = "home", []string{"-c", "fixture-user@" + f.arch + "-linux"}
		}
		mode := c.args[7]
		want := []string{"run", "--no-update-lock-file", "--inputs-from", ref, "nixpkgs#nh", "--", target, mode, ref}
		want = append(want, selector...)
		want = append(want, "--no-update-lock-file")
		dry := len(c.args) == 13 && c.args[12] == "--dry"
		if dry {
			want = append(want, "--dry")
		}
		if !reflect.DeepEqual(c.args, want) {
			t.Fatalf("nh got %q; want %q", c.args, want)
		}
		label := "nh-" + mode
		if dry {
			label += "-dry"
		}
		if err := f.tag(label); err != nil {
			return err
		}
		if label == "nh-switch" {
			f.layout = f.postLayout
			if f.postBrew != nil {
				f.brewStatus, f.brewOutput = f.postBrew.status, f.postBrew.output
			}
		}
		return nil
	}
	if len(c.args) >= 7 && c.args[0] == "run" {
		if !reflect.DeepEqual(c.args[:5], []string{"run", "--no-update-lock-file", "--no-write-lock-file", ref + "#dotfiles", "--"}) {
			t.Fatalf("app helper not pinned: %q", c.args)
		}
		helper, mode := c.args[5], c.args[6]
		var declaration, raw, cli, label string
		switch helper {
		case "_setapp":
			declaration, raw, cli, label = `["Keep"]`, f.setappPlan, "setapp-cli", "setapp-"+mode
		case "_vscode":
			declaration, raw, cli, label = `{"extensions":[],"editorVersion":"1.151.1"}`, f.vscodePlan, "code", "vscode-"+mode
		default:
			t.Fatalf("unexpected helper %q", helper)
		}
		want := []string{declaration, "--user", "fixture-user"}
		if mode == "apply" || helper == "_vscode" {
			want = append(want, "--cli", brewFixture+"/bin/"+cli)
		}
		if !reflect.DeepEqual(c.args[7:], want) {
			t.Fatalf("app args got %q; want %q", c.args[7:], want)
		}
		if err := f.tag(label); err != nil {
			return err
		}
		if label == "vscode-apply" && f.failPlanRemoval {
			if err := os.Remove(f.plan); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(f.plan, 0700); err != nil {
				t.Fatal(err)
			}
		}
		switch mode {
		case "plan":
			if c.in != nil {
				t.Fatal("plan attached stdin")
			}
			fmt.Fprintln(c.out, raw)
		case "apply":
			body, err := io.ReadAll(c.in)
			if err != nil || string(body) != raw+"\n" {
				t.Fatalf("apply was not given exact plan: %q %v", body, err)
			}
		default:
			t.Fatalf("unexpected mode %q", mode)
		}
		return nil
	}
	t.Fatalf("unexpected nix args: %q", c.args)
	return nil
}

func (f *fixture) enable(flags ...string) {
	for _, flag := range flags {
		f.r.env = append(f.r.env, flag+"=1")
	}
}

func (f *fixture) requireCalls(want ...string) {
	f.t.Helper()
	if !reflect.DeepEqual(f.calls, want) {
		f.t.Fatalf("calls got %v; want %v", f.calls, want)
	}
}

func (f *fixture) requirePlan(expected bool) {
	f.t.Helper()
	data, err := os.ReadFile(f.plan)
	if expected {
		if err != nil || string(data) != f.source+"\n" {
			f.t.Fatalf("preview got %q %v", data, err)
		}
	} else if !os.IsNotExist(err) {
		f.t.Fatalf("preview unexpectedly present %q %v", data, err)
	}
	if f.brewfile != "" {
		if _, err := os.Stat(f.brewfile); !os.IsNotExist(err) {
			f.t.Fatal("temporary Brewfile retained")
		}
	}
}

func TestBuildAndLinux(t *testing.T) {
	f := makeFixture(t)
	if err := f.r.run("build"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("source", "nh-build")
	f.requirePlan(false)
	f.calls = nil
	f.system = "Linux"
	f.arch = "aarch64"
	f.r.tty = func(io.Reader) bool { return true }
	if err := f.r.run("switch"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("sync", "source", "nh-switch-dry", "nh-switch")
	f.requirePlan(false)
}

func TestLinuxSwitchRequiresApprovalAfterPreview(t *testing.T) {
	for _, saved := range []bool{false, true} {
		for _, answer := range []string{"n\n", "yes\n", ""} {
			t.Run(fmt.Sprintf("saved=%t/answer=%q", saved, answer), func(t *testing.T) {
				f := makeFixture(t)
				f.system = "Linux"
				if saved {
					if err := f.r.run("diff"); err != nil {
						t.Fatal(err)
					}
					f.calls = nil
					f.out.Reset()
				}
				f.r.tty = func(io.Reader) bool { return answer != "" }
				f.r.in = strings.NewReader(answer)
				// Darwin-only flags must never approve a Linux switch.
				f.enable("DOTFILES_CONFIRM_ZAP")
				err := f.r.run("switch")
				want := []string{"source", "nh-switch-dry"}
				if !saved {
					want = append([]string{"sync"}, want...)
				}
				if answer == "yes\n" {
					if err != nil {
						t.Fatal(err)
					}
					want = append(want, "nh-switch")
				} else if err == nil {
					t.Fatal("activation proceeded without explicit approval")
				}
				f.requireCalls(want...)
				f.requirePlan(answer != "yes\n")
				if answer != "" {
					output := f.out.String()
					preview := strings.Index(output, "Previewing immutable source "+f.source)
					prompt := strings.Index(output, "Activate this exact configuration")
					if preview < 0 || prompt <= preview {
						t.Fatalf("confirmation not presented after preview: %q", output)
					}
				}
			})
		}
	}
}

func TestLinuxSwitchRejectsStalePreview(t *testing.T) {
	f := makeFixture(t)
	f.system = "Linux"
	if err := f.r.run("diff"); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	f.source = "/nix/store/changed-source"
	f.r.tty = func(io.Reader) bool { return true }
	if err := f.r.run("switch"); err == nil || !strings.Contains(err.Error(), "Local configuration changed after preview") {
		t.Fatalf("changed Linux preview: %v", err)
	}
	f.requireCalls("source")
	if raw, err := os.ReadFile(f.plan); err != nil || string(raw) != storeFixture+"\n" {
		t.Fatal("original preview modified")
	}
}

func TestDiffAndSwitchSavedPreview(t *testing.T) {
	f := makeFixture(t)
	if err := f.r.run("diff"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("source", "nh-switch-dry", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan")
	f.requirePlan(true)
	f.calls = nil
	if err := f.r.run("switch"); err == nil || err.Error() != consentError {
		t.Fatalf("noninteractive switch: %v", err)
	}
	f.requireCalls("source", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan")
	f.requirePlan(true)
	f.calls = nil
	f.enable("DOTFILES_CONFIRM_ZAP")
	if err := f.r.run("switch"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("source", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan", "nh-switch", "prefix", "taps", "brew-check", "brew-preview", "brew-cleanup", "setapp-apply", "vscode-apply")
	f.requirePlan(false)
}

func TestChangedPreviewRejectsBeforeActivation(t *testing.T) {
	f := makeFixture(t)
	if err := f.r.run("diff"); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	f.source = "/nix/store/changed-source"
	f.enable("DOTFILES_CONFIRM_ZAP")
	if err := f.r.run("switch"); err == nil || !strings.Contains(err.Error(), "Local configuration changed after preview") {
		t.Fatalf("changed preview: %v", err)
	}
	f.requireCalls("source")
	if raw, err := os.ReadFile(f.plan); err != nil || string(raw) != storeFixture+"\n" {
		t.Fatal("original preview modified")
	}
}

func TestAppRemovalsRequireSeparateConsent(t *testing.T) {
	for _, app := range []string{"setapp", "vscode"} {
		t.Run(app, func(t *testing.T) {
			f := makeFixture(t)
			if err := f.r.run("diff"); err != nil {
				t.Fatal(err)
			}
			// A new undeclared app appears after diff: switch must replan
			// and require consent for this new removal.
			if app == "setapp" {
				f.setappPlan = `{"ready":true,"install":[],"remove":["Extra"]}`
				f.enable("DOTFILES_CONFIRM_ZAP", "DOTFILES_CONFIRM_VSCODE_CLEANUP")
			} else {
				f.vscodePlan = `{"installed":{"test.extra":"1.0"},"install":[],"remove":["test.extra"]}`
				f.enable("DOTFILES_CONFIRM_ZAP", "DOTFILES_CONFIRM_SETAPP_CLEANUP")
			}
			f.calls = nil
			if err := f.r.run("switch"); err == nil || err.Error() != consentError {
				t.Fatalf("wrong consent accepted: %v", err)
			}
			f.requireCalls("source", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan")
			if !strings.Contains(f.out.String(), "Would remove: ") {
				t.Fatal("removal wasn't previewed")
			}
			f.enable("DOTFILES_CONFIRM_" + strings.ToUpper(app) + "_CLEANUP")
			f.calls = nil
			if err := f.r.run("switch"); err != nil {
				t.Fatal(err)
			}
			f.requireCalls("source", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan", "nh-switch", "prefix", "taps", "brew-check", "brew-preview", "brew-cleanup", "setapp-apply", "vscode-apply")
			f.requirePlan(false)
		})
	}
}

func TestActivationFailureNeverReconciles(t *testing.T) {
	f := makeFixture(t)
	f.enable("DOTFILES_CONFIRM_ZAP")
	f.failAt = "nh-switch"
	if err := f.r.run("switch"); exitCode(err) != 2 || strings.Contains(err.Error(), "System activation succeeded") {
		t.Fatalf("activation status: %v", err)
	}
	f.requireCalls("sync", "source", "nh-switch-dry", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan", "nh-switch")
	f.requirePlan(true)
	f.calls = nil
	f.failAt = "setapp-apply"
	if err := f.r.run("switch"); exitCode(err) != 2 {
		t.Fatalf("apply status: %v", err)
	}
	f.requireCalls("source", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan", "nh-switch", "prefix", "taps", "brew-check", "brew-preview", "brew-cleanup", "setapp-apply")
	f.requirePlan(true)
}

func TestPostActivationFailureReportsPartialSuccess(t *testing.T) {
	for _, tc := range []struct {
		failAt, phase string
		forbidden     []string
	}{
		{"brew-cleanup", "Homebrew cleanup", []string{"setapp-apply", "vscode-apply"}},
		{"setapp-apply", "Setapp reconciliation", []string{"vscode-apply"}},
		{"vscode-apply", "VS Code reconciliation", nil},
	} {
		t.Run(tc.failAt, func(t *testing.T) {
			f := makeFixture(t)
			f.enable("DOTFILES_CONFIRM_ZAP")
			f.failAt = tc.failAt
			err := f.r.run("switch")
			if exitCode(err) != 2 {
				t.Fatalf("original failure status lost: %v", err)
			}
			for _, phrase := range []string{"System activation succeeded", tc.phase, "just diff", "just switch", "rollback"} {
				if !strings.Contains(err.Error(), phrase) {
					t.Errorf("missing %q in failure: %v", phrase, err)
				}
			}
			if !slices.Contains(f.calls, "nh-switch") {
				t.Fatal("activation did not run")
			}
			for _, step := range tc.forbidden {
				if slices.Contains(f.calls, step) {
					t.Fatalf("later phase ran after failure: %v", f.calls)
				}
			}
			f.requirePlan(true)
		})
	}
}

func TestPostActivationPreviewCleanupFailureReportsSuccess(t *testing.T) {
	f := makeFixture(t)
	f.enable("DOTFILES_CONFIRM_ZAP")
	f.failPlanRemoval = true
	err := f.r.run("switch")
	for _, phrase := range []string{"System activation succeeded", "preview cleanup", "just diff"} {
		if err == nil || !strings.Contains(err.Error(), phrase) {
			t.Errorf("missing %q in failure: %v", phrase, err)
		}
	}
	info, statErr := os.Stat(f.plan)
	if statErr != nil || !info.IsDir() {
		t.Fatalf("unexpected preview directory removed: %v", statErr)
	}
}

func TestBrewPreviewMarkers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		text   string
		ok     bool
	}{
		{"clean", 0, "", true},
		{"old-marker", 1, brewOutput, true},
		{"pinned-marker", 1, brewPinnedOutput, true},
		{"failed", 1, "Error: invalid Brewfile", false},
		{"marker-with-error", 1, brewOutput + "\nError: cleanup failed", false},
		{"zero-with-error", 0, "Error: cleanup failed", false},
		{"partial-marker", 1, "Would uninstall casks:\nremove-me", false},
		{"higher-error", 2, brewPinnedOutput, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := makeFixture(t)
			f.brewStatus, f.brewOutput = tc.status, tc.text
			if err := os.WriteFile(f.plan, []byte("stale\n"), 0600); err != nil {
				t.Fatal(err)
			}
			err := f.r.run("diff")
			if (err == nil) != tc.ok {
				t.Fatalf("Brew result %v", err)
			}
			f.requirePlan(tc.ok)
			if !tc.ok {
				f.requireCalls("source", "nh-switch-dry", "prefix", "taps", "brew-preview")
				if (tc.status != 0 && exitCode(err) != tc.status) || !strings.Contains(err.Error(), "Homebrew cleanup preview failed; not activating cleanup.") {
					t.Fatalf("incorrect error: %v", err)
				}
			}
		})
	}
}

func TestFreshAndInvalidPrefixes(t *testing.T) {
	f := makeFixture(t)
	f.layout = "fresh"
	f.postBrew = &brewFixtureOutput{0, ""}
	f.setappPlan = `{"ready":false,"reason":"Setapp is not installed"}`
	f.enable("DOTFILES_CONFIRM_ZAP")
	if err := f.r.run("switch"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("sync", "source", "nh-switch-dry", "prefix", "taps", "setapp-plan", "vscode-plan", "nh-switch", "prefix", "taps", "brew-check", "brew-preview", "brew-cleanup", "setapp-apply", "vscode-apply")
	f.requirePlan(false)
	if !strings.Contains(f.out.String(), "No existing Homebrew packages") || !strings.Contains(f.out.String(), "Skipped: Setapp is not installed") {
		t.Fatal("fresh installation not explained")
	}
	f.calls = nil
	f.layout = "existing"
	f.brewStatus, f.brewOutput = 1, brewOutput
	if err := f.r.run("diff"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.out.String(), "Existing official Homebrew prefix will be adopted") {
		t.Fatal("existing adoption not explained")
	}
	f.calls = nil
	f.failAt = "prefix"
	if err := f.r.run("switch"); err == nil {
		t.Fatal("failed prefix check accepted")
	}
	f.requireCalls("source", "prefix")
}

func TestMalformedPlanOrSourceFailsClosed(t *testing.T) {
	for _, kind := range []string{"source", "setapp", "vscode"} {
		t.Run(kind, func(t *testing.T) {
			f := makeFixture(t)
			switch kind {
			case "source":
				f.source = "/tmp/src"
			case "setapp":
				f.setappPlan = `{"ready":true,"install":[]}`
			case "vscode":
				f.vscodePlan = `{"install":[],"remove":null}`
			}
			f.enable("DOTFILES_CONFIRM_ZAP")
			if err := f.r.run("switch"); err == nil {
				t.Fatal("malformed input accepted")
			}
			f.requirePlan(false)
			if slices.Contains(f.calls, "nh-switch") || slices.Contains(f.calls, "setapp-apply") || slices.Contains(f.calls, "vscode-apply") {
				t.Fatalf("malformed input activated: %v", f.calls)
			}
		})
	}
}

func TestTTYConsentAndSymlinkPreview(t *testing.T) {
	f := makeFixture(t)
	other := filepath.Join(f.r.root, "unrelated")
	if err := os.WriteFile(other, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, f.plan); err != nil {
		t.Fatal(err)
	}
	if err := f.r.run("switch"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("symlink accepted: %v", err)
	}
	if err := f.r.run("diff"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "unrelated" {
		t.Fatal("unrelated file modified")
	}
	f.r.tty = func(io.Reader) bool { return true }
	f.r.in = strings.NewReader("n\n")
	if err := f.r.run("switch"); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("declined consent accepted: %v", err)
	}
	f.r.in = strings.NewReader("yes\n")
	if err := f.r.run("switch"); err != nil {
		t.Fatal(err)
	}
	f.requirePlan(false)
}

func TestCanonicalBrewPlan(t *testing.T) {
	marker := "\nRun `brew bundle cleanup --force` to make these changes."
	plan, err := parseBrewTargets(1, "Would uninstall casks:\nz-app\na-app\nWould uninstall formulae:\nuser/tap/foo@2\nWould untap:\nuser/tap\nWould uninstall Mac App Store apps:\nSample App (12345)"+marker)
	if err != nil || len(plan) != 5 {
		t.Fatalf("canonical plan: %v %v", plan, err)
	}
	for _, target := range []brewTarget{{"cask", "z-app"}, {"cask", "a-app"}, {"formula", "user/tap/foo@2"}, {"tap", "user/tap"}, {"mas", "Sample App (12345)"}} {
		if _, ok := plan[target]; !ok {
			t.Fatalf("missing typed target %v", target)
		}
	}
	reordered, err := parseBrewTargets(1, "Would uninstall Mac App Store apps:\nSample App (12345)\nWould untap:\nuser/tap\nWould uninstall formulae:\nuser/tap/foo@2\nWould uninstall casks:\na-app\nz-app"+marker)
	if err != nil || !reflect.DeepEqual(reordered, plan) {
		t.Fatalf("reordered plan: %v %v", reordered, err)
	}
	cache, err := parseBrewTargets(0, "Would `brew cleanup`:\nWould remove: /tmp/old-keg (1K)"+marker)
	if err != nil || len(cache) != 0 {
		t.Fatalf("cache-only plan: %v %v", cache, err)
	}
	for _, tc := range []struct {
		status int
		text   string
	}{
		{1, "Would uninstall VSCode extensions:\nexample.extension" + marker},
		{1, "Would uninstall casks:\nfirst second" + marker},
		{1, "Would uninstall casks:\nfirst\nfirst" + marker},
		{1, "Would uninstall casks:" + marker},
		{0, "Would uninstall casks:\nfirst" + marker},
		{1, "Would uninstall Mac App Store apps:\nnot-an-id" + marker},
		{0, "Would `brew cleanup`:\n==> Would autoremove 1 unneeded formula:\nextra" + marker},
		{0, marker},
		{1, "Would uninstall casks:\nfirst" + marker + "\nunexpected output"},
	} {
		if _, err := parseBrewTargets(tc.status, tc.text); err == nil {
			t.Fatalf("unexpected preview accepted: %q", tc.text)
		}
	}
}

func TestHomebrewDriftStopsCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, layout, cleanup string
		post                  *brewFixtureOutput
		failAt, message       string
	}{
		{"new cask", "managed", "none", &brewFixtureOutput{1, strings.Replace(brewOutput, "remove-me", "remove-me\nnew-app", 1)}, "", "unapproved removal: cask new-app"},
		{"new MAS app on fresh machine", "fresh", "none", &brewFixtureOutput{1, "Would uninstall Mac App Store apps:\nExisting App (54321)\nRun `brew bundle cleanup --force` to make these changes."}, "", "unapproved removal: mas Existing App (54321)"},
		{"new formula", "managed", "none", &brewFixtureOutput{1, strings.Replace(brewOutput, "Would uninstall casks:", "Would uninstall formulae:", 1)}, "", "unapproved removal: formula remove-me"},
		{"failed post-install preview", "managed", "none", &brewFixtureOutput{1, "Error: bad Brewfile"}, "", "Homebrew cleanup preview failed"},
		{"missing declaration", "managed", "none", nil, "brew-check", "Homebrew cleanup not performed"},
		{"old destructive configuration", "managed", "zap", nil, "", "Unsafe Homebrew activation cleanup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := makeFixture(t)
			f.layout, f.activationCleanup, f.postBrew, f.failAt = tc.layout, tc.cleanup, tc.post, tc.failAt
			f.enable("DOTFILES_CONFIRM_ZAP")
			err := f.r.run("switch")
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("drift result: %v", err)
			}
			for _, forbidden := range []string{"brew-cleanup", "setapp-apply", "vscode-apply"} {
				if slices.Contains(f.calls, forbidden) {
					t.Fatalf("unapproved cleanup ran: %v", f.calls)
				}
			}
			if tc.cleanup == "zap" {
				if slices.Contains(f.calls, "nh-switch") {
					t.Fatal("old unchecked activation ran")
				}
			} else {
				f.requirePlan(true)
			}
		})
	}
}

func TestHomebrewAdoptionMayShrinkApprovedPlan(t *testing.T) {
	f := makeFixture(t)
	f.layout = "existing"
	f.brewOutput = strings.Replace(brewOutput, "remove-me", "remove-me\nnow-needed", 1)
	f.postBrew = &brewFixtureOutput{1, brewOutput}
	f.enable("DOTFILES_CONFIRM_ZAP")
	if err := f.r.run("switch"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("sync", "source", "nh-switch-dry", "prefix", "taps", "brew-preview", "setapp-plan", "vscode-plan",
		"nh-switch", "prefix", "taps", "brew-check", "brew-preview", "brew-cleanup", "setapp-apply", "vscode-apply")
	f.requirePlan(false)
}

// Exercise the real public Go entry point with inert commands, not the
// injected command runner. No actual Nix, nh, brew, or app command runs.
func TestRunRejectsUnselectedSource(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("git", "printf 'dotfiles-preview\\n'")
	write("bash", "printf '/tmp/not-a-store-source\\n'")
	// Even an accidentally executed later command should be inert.
	write("nix", "exit 99")
	t.Setenv("PATH", bin)
	var out, stderr bytes.Buffer
	err := Run(root, "diff", os.Environ(), strings.NewReader(""), &out, &stderr)
	if err == nil || err.Error() != sourceError {
		t.Fatalf("Run error %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "dotfiles-preview")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plan unexpectedly written")
	}
}
