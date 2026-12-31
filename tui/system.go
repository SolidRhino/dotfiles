package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
	"github.com/SolidRhino/dotfiles/tui/internal/rebuild"
)

type rebuildAction func(root, mode string, env []string, in io.Reader, out, stderr io.Writer) error

type systemRunner struct {
	root    string
	env     []string
	in      io.Reader
	out     io.Writer
	stderr  io.Writer
	rebuild rebuildAction
}

func (r systemRunner) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = r.root
	cmd.Env = r.env
	return cmd
}

func (r systemRunner) run(name string, args ...string) error {
	cmd := r.command(name, args...)
	cmd.Stdin = r.in
	cmd.Stdout = r.out
	cmd.Stderr = r.stderr
	return cmd.Run()
}

func (r systemRunner) output(name string, args ...string) ([]byte, error) {
	return r.command(name, args...).Output()
}

func (r systemRunner) warn(format string, args ...any) {
	fmt.Fprintf(r.stderr, presentation.ForWriter(r.stderr).Warning("sync: ")+format+", evaluating the local tree\n", args...)
}

// Sync is a convenience, never a precondition for a rebuild. A tracked change,
// missing upstream, unreachable origin, divergent history, or any collision
// leaves local files untouched. Do not replace this with an ordinary git pull.
func (r systemRunner) sync() {
	if out, err := r.output("git", "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(string(out)) != "true" {
		r.warn("not a git checkout")
		return
	}
	status, err := r.output("git", "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		r.warn("cannot inspect tracked files")
		return
	}
	if len(status) != 0 {
		r.warn("tracked files are modified")
		return
	}
	branch, err := r.output("git", "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	upstream := strings.TrimSpace(string(branch))
	if err != nil || upstream == "" {
		r.warn("no upstream branch")
		return
	}
	// Capture successful credential-helper noise; do not allow a prompt
	// to hang an unattended operation.
	fetch := r.command("git", "fetch", "--quiet")
	fetch.Env = append(withoutEnv(r.env, "GIT_TERMINAL_PROMPT"), "GIT_TERMINAL_PROMPT=0")
	if out, err := fetch.CombinedOutput(); err != nil {
		r.warn("cannot reach origin")
		fmt.Fprintln(r.stderr, strings.TrimRight(string(out), "\n"))
		return
	}
	counts, err := r.output("git", "rev-list", "--left-right", "--count", "HEAD..."+upstream)
	fields := strings.Fields(string(counts))
	if err != nil || len(fields) != 2 {
		r.warn("cannot compare with %s", upstream)
		return
	}
	ahead, aerr := strconv.Atoi(fields[0])
	behind, berr := strconv.Atoi(fields[1])
	if aerr != nil || berr != nil || ahead < 0 || behind < 0 {
		r.warn("cannot compare with %s", upstream)
		return
	}
	if behind == 0 {
		return
	}
	if ahead != 0 {
		r.warn("%d local commit(s) diverge from %s", ahead, upstream)
		return
	}
	before, err := r.output("git", "rev-parse", "HEAD")
	if err != nil {
		r.warn("cannot determine previous revision")
		return
	}
	// The initial tracked-files check cannot see ignored/untracked files.
	// --no-overwrite-ignore is essential: --ff-only alone silently overwrites
	// ignored collisions and is not sufficient to protect local work.
	if err := r.run("git", "merge", "--ff-only", "--quiet", "--no-overwrite-ignore", upstream); err != nil {
		r.warn("fast-forward to %s would overwrite a local file", upstream)
		return
	}
	if err := r.run("git", "--no-pager", "log", "--oneline", "--no-decorate", strings.TrimSpace(string(before))+"..HEAD"); err != nil {
		r.warn("could not display the updated commits")
	}
}

// Show only the recognized public pins, never the entire metadata or any
// private input URL. Direct root inputs may use a disambiguated lock node;
// brew-src is nested under nix-homebrew and retained for continuity.
func printInputs(out io.Writer, raw []byte) error {
	type lockedInput struct {
		Rev          string `json:"rev"`
		LastModified int64  `json:"lastModified"`
	}
	type node struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
		Locked lockedInput                `json:"locked"`
	}
	var metadata struct {
		Locks struct {
			Root  string          `json:"root"`
			Nodes map[string]node `json:"nodes"`
		} `json:"locks"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return errors.New("invalid flake metadata")
	}
	root, exists := metadata.Locks.Nodes[metadata.Locks.Root]
	if !exists {
		return errors.New("flake metadata missing lock root")
	}
	pins := map[string]string{}
	for name, ref := range root.Inputs {
		switch name {
		case "nixpkgs", "nix-darwin", "nix-homebrew", "home-manager", "nixvim", "nix4vscode",
			"firefox-darwin", "betterfox", "omp-nix", "mcp-nixos", "claude-code-nix", "flake-parts", "git-hooks":
		default:
			if !strings.HasPrefix(name, "brew-tap-") {
				continue
			}
		}
		var nodeName string
		if err := json.Unmarshal(ref, &nodeName); err != nil {
			return fmt.Errorf("unrecognized lock reference for %s", name)
		}
		pins[name] = nodeName
	}
	if _, exists := metadata.Locks.Nodes["brew-src"]; exists {
		pins["brew-src"] = "brew-src"
	}
	names := make([]string, 0, len(pins))
	for name := range pins {
		names = append(names, name)
	}
	sort.Strings(names)
	style := presentation.ForWriter(out)
	if style.Interactive {
		fmt.Fprintln(out, style.Heading("LOCKED INPUTS"))
		fmt.Fprintf(out, "%-24s %-9s %s\n", "INPUT", "REVISION", "UPDATED (UTC)")
	}
	for _, name := range names {
		n, exists := metadata.Locks.Nodes[pins[name]]
		if !exists || len(n.Locked.Rev) < 7 || n.Locked.LastModified <= 0 {
			return fmt.Errorf("missing locked revision or timestamp for %s", name)
		}
		updated := time.Unix(n.Locked.LastModified, 0).UTC()
		if style.Interactive {
			fmt.Fprintf(out, "%-24s %s   %s\n", name, style.Accent(n.Locked.Rev[:7]), updated.Format("2006-01-02 15:04"))
		} else {
			fmt.Fprintf(out, "%s: %s %s\n", name, n.Locked.Rev[:7], updated.Format(time.RFC3339))
		}
	}
	return nil
}

// The CLI and TUI share both orchestration and the immutable-source rebuild.
func (r systemRunner) runRebuild(name string) error {
	run := r.rebuild
	if run == nil {
		run = rebuild.Run
	}
	return run(r.root, name, r.env, r.in, r.out, r.stderr)
}

func (r systemRunner) action(name string) error {
	switch name {
	case "check":
		return r.run("just", "check")
	case "sync":
		r.sync()
		return nil
	case "build", "diff":
		r.sync()
		return r.runRebuild(name)
	case "switch":
		return r.runRebuild(name)
	case "doctor":
		return r.run("bash", "scripts/doctor.sh")
	case "inputs":
		cmd := r.command("nix", "flake", "metadata", "--json", "--no-update-lock-file", "--no-write-lock-file")
		cmd.Stderr = r.stderr
		raw, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("could not read locked inputs: %w", err)
		}
		return printInputs(r.out, raw)
	case "clean":
		return r.run("nix", "run", "--inputs-from", ".", "nixpkgs#nh", "--", "clean", "all", "--keep", "5")
	case "git-status":
		return r.run("git", "status", "--short")
	case "fmt", "lint", "eval", "eval-nixos", "backup", "shell", "update":
		// Check/build definitions belong to Nix and the thin Just task layer.
		return r.run("just", name)
	}
	return errors.New("unknown system action")
}

func isSystemAction(name string) bool {
	switch name {
	case "check", "sync", "build", "diff", "switch", "doctor", "inputs", "update", "clean", "git-status",
		"fmt", "lint", "eval", "eval-nixos", "backup", "shell":
		return true
	}
	return false
}

// A NixOS host imports this repository through its own private, hardware-aware
// flake. The standalone Home Manager switch must never overwrite that profile.
func guardStandaloneSwitch(platform string, stat func(string) (os.FileInfo, error)) error {
	if platform != "linux" {
		return nil
	}
	_, err := stat("/etc/NIXOS")
	if err == nil {
		return errors.New("this checkout's switch targets standalone Home Manager, not the NixOS system; use the private NixOS host flake")
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("cannot determine whether Linux is a NixOS host; refusing standalone activation: %w", err)
	}
	return nil
}

func systemAction(root, name string, c console, menu bool) error {
	return systemActionWithRebuild(root, name, c, menu, nil, func() error {
		return guardStandaloneSwitch(runtime.GOOS, os.Lstat)
	})
}

func systemActionWithRebuild(root, name string, c console, menu bool, run rebuildAction, guardSwitch func() error) error {
	// All entry points (CLI, Just wrapper, and interactive menu) share the
	// same guard before the confirmation prompt or any activation work.
	if name == "switch" {
		if err := guardSwitch(); err != nil {
			return err
		}
	}
	env := os.Environ()
	if menu {
		if name == "switch" {
			if !c.confirm("Run switch? It can remove undeclared apps and activate the system.") {
				return errors.New("cancelled")
			}
		}
		if name == "clean" && !c.confirm("Delete old generations and collect garbage (keep five)?") {
			return errors.New("cancelled")
		}
		// TUI activation must show the normal rebuild confirmation regardless
		// of automation flags inherited from a parent process.
		env = withoutEnv(env, "DOTFILES_CONFIRM_ZAP", "DOTFILES_CONFIRM_SETAPP_CLEANUP", "DOTFILES_CONFIRM_VSCODE_CLEANUP")
	}
	r := systemRunner{root: root, env: env, in: os.Stdin, out: c.out, stderr: os.Stderr, rebuild: run}
	return r.action(name)
}
