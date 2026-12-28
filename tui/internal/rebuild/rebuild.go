// Package rebuild implements the immutable preview and activation workflow.
// Reconciliation always uses app helpers from the selected, locked source.
package rebuild

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
	"github.com/charmbracelet/x/term"
)

const (
	sourceError  = "Cannot select a locked flake source"
	consentError = "Noninteractive macOS activation requires DOTFILES_CONFIRM_ZAP=1; Setapp removals require DOTFILES_CONFIRM_SETAPP_CLEANUP=1; VS Code removals require DOTFILES_CONFIRM_VSCODE_CLEANUP=1."
)

type command struct {
	name        string
	args        []string
	env         []string
	in          io.Reader
	out, stderr io.Writer
}

type runner struct {
	root        string
	env         []string
	in          io.Reader
	out, stderr io.Writer
	execute     func(command) error
	stat        func(string) (os.FileInfo, error)
	readFile    func(string) ([]byte, error)
	tty         func(io.Reader) bool
}

type exitError interface {
	error
	ExitCode() int
}

func exitCode(err error) int {
	var e exitError
	if errors.As(err, &e) {
		return e.ExitCode()
	}
	return -1
}

// Run executes only the chosen mode. It is also used by the shared CLI/TUI
// dispatcher. The caller retains responsibility for any preceding Git sync
// for build/diff; switch syncs only when no saved preview exists.
func Run(root, mode string, env []string, in io.Reader, out, stderr io.Writer) error {
	if env == nil {
		env = os.Environ()
	}
	r := runner{root: root, env: env, in: in, out: out, stderr: stderr, stat: os.Stat, readFile: os.ReadFile,
		tty: func(in io.Reader) bool {
			file, ok := in.(*os.File)
			return ok && term.IsTerminal(file.Fd())
		},
	}
	r.execute = func(c command) error {
		cmd := exec.Command(c.name, c.args...)
		cmd.Dir, cmd.Env = root, c.env
		cmd.Stdin, cmd.Stdout, cmd.Stderr = c.in, c.out, c.stderr
		return cmd.Run()
	}
	return r.run(mode)
}

func (r runner) runCommand(name string, args ...string) error {
	return r.execute(command{name: name, args: args, env: r.env, in: r.in, out: r.out, stderr: r.stderr})
}

// Capture stdout only; forward diagnostics to stderr. Nil input means EOF
// for noninteractive commands, never a user's pending confirmation.
func (r runner) output(name string, args ...string) (string, error) {
	var b bytes.Buffer
	err := r.execute(command{name: name, args: args, env: r.env, out: &b, stderr: r.stderr})
	return strings.TrimRight(b.String(), "\n"), err
}

func (r runner) envValue(key string) string {
	for i := len(r.env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(r.env[i], key+"="); ok {
			return v
		}
	}
	return ""
}

func brewEnv(env []string) []string {
	var result []string
	for _, v := range env {
		key, _, _ := strings.Cut(v, "=")
		switch key {
		case "HOMEBREW_NO_ASK", "HOMEBREW_BUNDLE_FORCE", "HOMEBREW_NO_AUTO_UPDATE", "HOMEBREW_NO_ANALYTICS":
		default:
			result = append(result, v)
		}
	}
	return append(result, "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1")
}

type snapshot struct {
	r                                     runner
	path, ref, username, hostname, system string
	target                                string
	selector                              []string
}

func (r runner) snapshot() (snapshot, error) {
	s := snapshot{r: r}
	path, err := r.output("bash", filepath.Join(r.root, "scripts", "personal-source.sh"))
	if err != nil {
		return s, err
	}
	// The selected source must be a single absolute store object, never an
	// arbitrary work tree (or a relative path escaping /nix/store).
	if filepath.Dir(path) != "/nix/store" || filepath.Clean(path) != path || strings.ContainsAny(path, "\n\r\x00") {
		return s, errors.New(sourceError)
	}
	info, err := r.stat(filepath.Join(path, "flake.lock"))
	if err != nil || !info.Mode().IsRegular() {
		return s, errors.New(sourceError)
	}
	data, err := r.readFile(filepath.Join(path, "identity.json"))
	if err != nil {
		return s, err
	}
	var identity struct {
		Username string `json:"username"`
		Hostname string `json:"hostname"`
	}
	if err = json.Unmarshal(data, &identity); err != nil || identity.Username == "" || identity.Hostname == "" {
		return s, errors.New("Cannot read selected source identity")
	}
	s.path, s.ref = path, "path:"+path
	s.username, s.hostname = identity.Username, identity.Hostname
	s.system, err = r.output("uname", "-s")
	if err != nil {
		return s, err
	}
	switch s.system {
	case "Darwin":
		s.target, s.selector = "darwin", []string{"-H", s.hostname}
	case "Linux":
		arch, err := r.output("uname", "-m")
		if err != nil {
			return s, err
		}
		s.target, s.selector = "home", []string{"-c", s.username + "@" + arch + "-linux"}
	default:
		return s, fmt.Errorf("Unsupported platform: %s", s.system)
	}
	return s, nil
}

func (s snapshot) nh(mode string, args ...string) error {
	cmd := []string{"run", "--no-update-lock-file", "--inputs-from", s.ref, "nixpkgs#nh", "--", s.target, mode, s.ref}
	cmd = append(cmd, s.selector...)
	cmd = append(cmd, "--no-update-lock-file")
	return s.r.runCommand("nix", append(cmd, args...)...)
}

func (s snapshot) evalArg(kind, attr string) (string, error) {
	return s.r.output("nix", "eval", "--no-update-lock-file", kind, s.ref+"#darwinConfigurations."+s.hostname+".config."+attr)
}

func (s snapshot) brewPrefix() (string, error) {
	return s.evalArg("--raw", "homebrew.prefix")
}

var (
	removalMarker = regexp.MustCompile(`(?m)^Would (uninstall |untap:)`)
	forceMarker   = regexp.MustCompile("(?m)^Run `brew bundle cleanup --force`( with the same options)? to make these changes\\.$")
	errorMarker   = regexp.MustCompile(`(?m)^Error:`)
)

func isBrewPreview(status int, output string) bool {
	return !errorMarker.MatchString(output) && (status == 0 || (status == 1 &&
		removalMarker.MatchString(output) && forceMarker.MatchString(output)))
}

func (s snapshot) brewPreview() error {
	if s.system != "Darwin" {
		return nil
	}
	f, err := os.CreateTemp("", "dotfiles-brewfile-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// eval --raw writes bytes directly, rather than a shell command
	// substitution that would discard trailing newlines.
	brewfileAttr := s.ref + "#darwinConfigurations." + s.hostname + ".config.homebrew.brewfile"
	err = s.r.execute(command{name: "nix", args: []string{"eval", "--no-update-lock-file", "--raw", brewfileAttr}, env: s.r.env, out: f, stderr: s.r.stderr})
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	prefix, err := s.brewPrefix()
	if err != nil {
		return err
	}
	layout, err := s.r.output("bash", filepath.Join(s.path, "nix", "activation", "check-homebrew-prefix.sh"), prefix)
	if err != nil {
		return err
	}
	if err = s.r.execute(command{name: "bash", args: []string{filepath.Join(s.path, "nix", "activation", "prepare-homebrew-taps.sh"), "preview", prefix}, env: s.r.env, out: s.r.out, stderr: s.r.stderr}); err != nil {
		return err
	}
	switch layout {
	case "fresh":
		fmt.Fprintln(s.r.out, "Fresh Homebrew prefix; nix-homebrew will install it during activation.")
		fmt.Fprintln(s.r.out, "No existing Homebrew packages or preferences to preview.")
		return nil
	case "existing":
		fmt.Fprintln(s.r.out, "Existing official Homebrew prefix will be adopted by nix-homebrew (implementation replaced; packages retained).")
	case "managed":
	default:
		return fmt.Errorf("Unexpected Homebrew layout: %s", layout)
	}
	fmt.Fprintln(s.r.out, presentation.Heading(s.r.out, "Homebrew cleanup preview (no packages or preferences removed):"))
	// Never attach a terminal to the cleanup preview: brew can prompt even
	// without --force. Nil stdin is /dev/null, and both outputs are captured
	// into a common buffer. Never use --force, --install or --zap here.
	var b bytes.Buffer
	err = s.r.execute(command{name: filepath.Join(prefix, "bin", "brew"), args: []string{"bundle", "cleanup", "--file=" + f.Name()}, env: brewEnv(s.r.env), out: &b, stderr: &b})
	output := strings.TrimRight(b.String(), "\n")
	fmt.Fprintln(s.r.out, output)
	status := 0
	if err != nil {
		status = exitCode(err)
	}
	if isBrewPreview(status, output) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Homebrew cleanup preview failed; not activating. %w", err)
	}
	return errors.New("Homebrew cleanup preview failed; not activating.")
}

type setappPlan struct {
	Ready   *bool    `json:"ready"`
	Reason  string   `json:"reason"`
	Install []string `json:"install"`
	Remove  []string `json:"remove"`
}

type vscodeInstall struct {
	ID   string  `json:"id"`
	From *string `json:"from"`
	To   string  `json:"to"`
}

type vscodePlan struct {
	Install []vscodeInstall `json:"install"`
	Remove  []string        `json:"remove"`
}

type appPlans struct {
	setappApps, setappRaw     string
	vscodeManifest, vscodeRaw string
	setapp                    setappPlan
	vscode                    vscodePlan
}

func (s snapshot) appArgs(helper string, args ...string) []string {
	// Execute the helpers from the exact selected flake, not the current
	// checkout or the packaged binary running this orchestration.
	return append([]string{"run", "--no-update-lock-file", "--no-write-lock-file", s.ref + "#dotfiles", "--", helper}, args...)
}

func (s snapshot) appPreview() (appPlans, error) {
	var p appPlans
	if s.system != "Darwin" {
		return p, nil
	}
	var err error
	p.setappApps, err = s.evalArg("--json", "homebrew.setappApps")
	if err != nil {
		return p, err
	}
	p.setappRaw, err = s.r.output("nix", s.appArgs("_setapp", "plan", p.setappApps, "--user", s.username)...)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal([]byte(p.setappRaw), &p.setapp); err != nil || p.setapp.Ready == nil {
		return p, errors.New("Invalid Setapp preview")
	}
	fmt.Fprintln(s.r.out, presentation.Heading(s.r.out, "Setapp preview (no apps installed or removed):"))
	if *p.setapp.Ready {
		if p.setapp.Install == nil || p.setapp.Remove == nil {
			return p, errors.New("Invalid Setapp preview")
		}
		for _, x := range p.setapp.Install {
			fmt.Fprintln(s.r.out, presentation.ForWriter(s.r.out).Success("Would install: ")+x)
		}
		for _, x := range p.setapp.Remove {
			fmt.Fprintln(s.r.out, presentation.ForWriter(s.r.out).Warning("Would remove: ")+x)
		}
		if len(p.setapp.Install)+len(p.setapp.Remove) == 0 {
			fmt.Fprintln(s.r.out, "Declared apps already match.")
		}
	} else {
		if p.setapp.Reason == "" || len(p.setapp.Install)+len(p.setapp.Remove) != 0 {
			return p, errors.New("Invalid Setapp preview")
		}
		fmt.Fprintln(s.r.out, "Skipped: "+p.setapp.Reason)
	}

	p.vscodeManifest, err = s.evalArg("--raw", "home-manager.users."+s.username+".home.file.\".config/vscode/nix4vscode-extensions.json\".text")
	if err != nil {
		return p, err
	}
	prefix, err := s.brewPrefix()
	if err != nil {
		return p, err
	}
	p.vscodeRaw, err = s.r.output("nix", s.appArgs("_vscode", "plan", p.vscodeManifest, "--user", s.username, "--cli", filepath.Join(prefix, "bin", "code"))...)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal([]byte(p.vscodeRaw), &p.vscode); err != nil || p.vscode.Install == nil || p.vscode.Remove == nil {
		return p, errors.New("Invalid VS Code preview")
	}
	fmt.Fprintln(s.r.out, presentation.Heading(s.r.out, "VS Code extension preview (no extensions installed or removed):"))
	for _, x := range p.vscode.Install {
		if x.ID == "" || x.To == "" {
			return p, errors.New("Invalid VS Code preview")
		}
		msg := "Would install: " + x.ID + "@" + x.To
		if x.From != nil {
			msg += " (was " + *x.From + ")"
		}
		fmt.Fprintln(s.r.out, msg)
	}
	for _, x := range p.vscode.Remove {
		fmt.Fprintln(s.r.out, presentation.ForWriter(s.r.out).Warning("Would remove: ")+x)
	}
	if len(p.vscode.Install)+len(p.vscode.Remove) == 0 {
		fmt.Fprintln(s.r.out, "Pinned extensions already match.")
	}
	return p, nil
}

func (s snapshot) replan() (appPlans, error) {
	if err := s.brewPreview(); err != nil {
		return appPlans{}, err
	}
	return s.appPreview()
}

func removePlan(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("Preview path is unexpectedly a directory")
	}
	return os.Remove(path)
}

func (s snapshot) preview(plan string) (appPlans, error) {
	if err := removePlan(plan); err != nil {
		return appPlans{}, err
	}
	fmt.Fprintln(s.r.out, presentation.Heading(s.r.out, "Previewing immutable source ")+s.path)
	if err := s.nh("switch", "--dry"); err != nil {
		return appPlans{}, err
	}
	p, err := s.replan()
	if err != nil {
		return p, err
	}
	// Write only after successful preview. O_EXCL refuses a newly-created
	// file or symlink at this path, instead of overwriting unrelated data.
	f, err := os.OpenFile(plan, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return p, err
	}
	_, err = fmt.Fprintln(f, s.path)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		_ = removePlan(plan)
		return p, errors.Join(err, closeErr)
	}
	return p, nil
}

func (s snapshot) confirm(p appPlans) error {
	if s.system != "Darwin" {
		return nil
	}
	r := s.r
	if r.envValue("DOTFILES_CONFIRM_ZAP") == "1" &&
		(len(p.setapp.Remove) == 0 || r.envValue("DOTFILES_CONFIRM_SETAPP_CLEANUP") == "1") &&
		(len(p.vscode.Remove) == 0 || r.envValue("DOTFILES_CONFIRM_VSCODE_CLEANUP") == "1") {
		return nil
	}
	if !r.tty(r.in) {
		return errors.New(consentError)
	}
	fmt.Fprint(r.out, presentation.ForWriter(r.out).Warning("Activate this exact configuration (including Homebrew zap and previewed Setapp and VS Code changes)? [y/N] "))
	answer, err := bufio.NewReader(r.in).ReadString('\n')
	answer = strings.TrimSpace(answer)
	if err != nil || (!strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes")) {
		return errors.New("Activation cancelled.")
	}
	return nil
}

func (s snapshot) apply(p appPlans) error {
	if s.system != "Darwin" {
		return nil
	}
	prefix, err := s.brewPrefix()
	if err != nil {
		return err
	}
	// Only the freshly displayed, exact approved plan reaches each helper.
	// Use a noninteractive pipe, not the user's terminal.
	run := func(raw, helper, declaration, cli string) error {
		return s.r.execute(command{name: "nix",
			args: s.appArgs(helper, "apply", declaration, "--user", s.username, "--cli", filepath.Join(prefix, "bin", cli)),
			env:  s.r.env, in: strings.NewReader(raw + "\n"), out: s.r.out, stderr: s.r.stderr})
	}
	if err = run(p.setappRaw, "_setapp", p.setappApps, "setapp-cli"); err != nil {
		return err
	}
	return run(p.vscodeRaw, "_vscode", p.vscodeManifest, "code")
}

func (r runner) run(mode string) error {
	switch mode {
	case "build", "diff", "switch":
	default:
		return fmt.Errorf("Unknown rebuild mode: %s", mode)
	}
	plan, err := r.output("git", "rev-parse", "--git-path", "dotfiles-preview")
	if err != nil {
		return err
	}
	if plan == "" {
		return errors.New("Cannot select preview path")
	}
	if !filepath.IsAbs(plan) {
		plan = filepath.Join(r.root, plan)
	}
	hasPlan := false
	if mode == "switch" {
		// No symlink/special file can masquerade as an approved preview.
		info, err := os.Lstat(plan)
		hasPlan = err == nil
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if hasPlan && !info.Mode().IsRegular() {
			return errors.New("Preview path is not a regular file; run just diff again.")
		}
		if !hasPlan {
			if err = r.runCommand("just", "sync"); err != nil {
				return err
			}
		}
	}
	s, err := r.snapshot()
	if err != nil {
		return err
	}
	switch mode {
	case "build":
		return s.nh("build")
	case "diff":
		_, err := s.preview(plan)
		return err
	}

	var p appPlans
	if hasPlan {
		data, err := os.ReadFile(plan)
		if err != nil {
			return err
		}
		if strings.TrimRight(string(data), "\n") != s.path {
			return errors.New("Local configuration changed after preview; run just diff again.")
		}
		// App inventory is mutable: plan again and display before approval,
		// even when the immutable source is unchanged.
		p, err = s.replan()
		if err != nil {
			return err
		}
	} else {
		p, err = s.preview(plan)
		if err != nil {
			return err
		}
	}
	if err = s.confirm(p); err != nil {
		return err
	}
	if err = s.nh("switch"); err != nil {
		return err
	}
	if err = s.apply(p); err != nil {
		return err
	}
	return removePlan(plan)
}
