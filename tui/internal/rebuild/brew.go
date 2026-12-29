package rebuild

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
)

// Bundle supports many other package managers. Limit both preview and cleanup
// to the types declared by our Brewfile; VS Code and Setapp have their own
// approved plans, and project runtimes are owned by mise.
var brewTypes = []string{"--formula", "--cask", "--tap", "--mas"}

func brewEnv(env []string, prefix string) []string {
	var result []string
	path := "/usr/bin:/bin:/usr/sbin:/sbin"
	for _, v := range env {
		key, value, _ := strings.Cut(v, "=")
		switch {
		case key == "PATH":
			path = value
		case strings.HasPrefix(key, "HOMEBREW_"):
			// Never inherit force, skip-type, or other cleanup policy from
			// the calling shell. Plan and cleanup use identical settings.
		default:
			result = append(result, v)
		}
	}
	return append(result, "PATH="+filepath.Join(prefix, "bin")+":"+path,
		"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ANALYTICS=1",
		"HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_COLOR=1",
		"HOMEBREW_NO_AUTOREMOVE=1", "HOMEBREW_NO_INSTALL_CLEANUP=1")
}

type brewTarget struct {
	kind, name string
}

type brewPlan struct {
	prefix  string
	targets map[brewTarget]struct{}
}

var (
	brewForceMarker = regexp.MustCompile("^Run `brew bundle cleanup --force`( with the same options)? to make these changes\\.$")
	brewName        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@/-]*$`)
	brewMASName     = regexp.MustCompile(`^[^[:cntrl:]]+ \([0-9]+\)$`)
)

// Parse the pinned Bundle's non-TTY output: Formatter.columns emits exactly
// one package per line when stdout is a pipe. Compare typed targets as a set;
// a different order does not change consent. Cache/old-keg pruning is not
// package removal, and implicit autoremove is explicitly disabled.
func parseBrewTargets(status int, output string) (map[brewTarget]struct{}, error) {
	targets := make(map[brewTarget]struct{})
	section := ""
	marker := false
	sectionCount := 0
	seen := make(map[string]bool)
	fail := func() (map[brewTarget]struct{}, error) {
		return nil, errors.New("Unrecognized Homebrew cleanup preview")
	}
	for _, line := range strings.Split(strings.TrimRight(output, "\n"), "\n") {
		if line == "" {
			continue
		}
		if marker || strings.Contains(line, "Error:") {
			return fail()
		}
		if brewForceMarker.MatchString(line) {
			if section != "" && sectionCount == 0 {
				return fail()
			}
			marker = true
			continue
		}
		kind := ""
		switch line {
		case "Would uninstall casks:":
			kind = "cask"
		case "Would uninstall formulae:":
			kind = "formula"
		case "Would untap:":
			kind = "tap"
		case "Would uninstall Mac App Store apps:":
			kind = "mas"
		case "Would `brew cleanup`:":
			kind = "cache"
		}
		if kind != "" {
			if seen[kind] || (section != "" && sectionCount == 0) {
				return fail()
			}
			seen[kind], section, sectionCount = true, kind, 0
			continue
		}
		if section == "cache" {
			// Recognize only the pinned brew cleanup's dry-run cache
			// messages. In particular, never accept an autoremove list.
			if !strings.HasPrefix(line, "Would remove: ") &&
				!strings.HasPrefix(line, "Would remove (broken link): ") &&
				!strings.HasPrefix(line, "Would remove (empty directory): ") &&
				!strings.HasPrefix(line, "Would prune ") {
				return fail()
			}
		} else {
			if section == "" || (section == "mas" && !brewMASName.MatchString(line)) ||
				(section != "mas" && !brewName.MatchString(line)) {
				return fail()
			}
			target := brewTarget{section, line}
			if _, duplicate := targets[target]; duplicate {
				return fail()
			}
			targets[target] = struct{}{}
		}
		sectionCount++
	}
	// Bundle exits 1 for undeclared packages and 0 for no package removals
	// (including a cache-only cleanup). Any other status is a real error.
	if (section != "" && !marker) ||
		(marker && section == "") ||
		(status == 1 && len(targets) == 0) ||
		(status == 0 && len(targets) != 0) ||
		(status != 0 && status != 1) {
		return fail()
	}
	return targets, nil
}

type brewContext struct {
	s                    snapshot
	prefix, layout, file string
}

func (s snapshot) brewContext() (brewContext, error) {
	ctx := brewContext{s: s}
	// An older configuration would still perform an unchecked zap inside
	// activation. Refuse it before calling nh switch.
	mode, err := s.evalArg("--raw", "homebrew.onActivation.cleanup")
	if err != nil {
		return ctx, err
	}
	if mode != "none" {
		return ctx, errors.New("Unsafe Homebrew activation cleanup; use an install-only configuration")
	}
	ctx.prefix, err = s.brewPrefix()
	if err != nil {
		return ctx, err
	}
	if !filepath.IsAbs(ctx.prefix) {
		return ctx, errors.New("Invalid Homebrew prefix")
	}
	ctx.layout, err = s.r.output("bash", filepath.Join(s.path, "nix", "activation", "check-homebrew-prefix.sh"), ctx.prefix)
	if err != nil {
		return ctx, err
	}
	if err = s.r.execute(command{name: "bash", args: []string{filepath.Join(s.path, "nix", "activation", "prepare-homebrew-taps.sh"), "preview", ctx.prefix}, env: s.r.env, out: s.r.out, stderr: s.r.stderr}); err != nil {
		return ctx, err
	}
	f, err := os.CreateTemp("", "dotfiles-brewfile-*")
	if err != nil {
		return ctx, err
	}
	ctx.file = f.Name()
	// Preserve the exact bytes from the selected immutable source.
	attr := s.ref + "#darwinConfigurations." + s.hostname + ".config.homebrew.brewfile"
	err = s.r.execute(command{name: "nix", args: []string{"eval", "--no-update-lock-file", "--raw", attr}, env: s.r.env, out: f, stderr: s.r.stderr})
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(ctx.file)
		return ctx, err
	}
	return ctx, nil
}

func (ctx brewContext) run(args []string, out, stderr io.Writer) error {
	return ctx.s.r.execute(command{name: filepath.Join(ctx.prefix, "bin", "brew"),
		args: args, env: brewEnv(ctx.s.r.env, ctx.prefix), out: out, stderr: stderr})
}

func (ctx brewContext) cleanupArgs() []string {
	return append([]string{"bundle", "cleanup", "--file=" + ctx.file}, brewTypes...)
}

func (ctx brewContext) plan() (brewPlan, error) {
	p := brewPlan{prefix: ctx.prefix}
	var out, stderr bytes.Buffer
	// Nil stdin and non-TTY stdout prevent Bundle from asking or executing
	// a cleanup during preview. Keep diagnostics separate from target names.
	err := ctx.run(ctx.cleanupArgs(), &out, &stderr)
	if stderr.Len() > 0 {
		fmt.Fprint(ctx.s.r.stderr, stderr.String())
	}
	if out.Len() > 0 {
		fmt.Fprint(ctx.s.r.out, out.String())
	}
	status := 0
	if err != nil {
		status = exitCode(err)
	}
	if !strings.Contains(stderr.String(), "Error:") {
		if targets, parseErr := parseBrewTargets(status, out.String()); parseErr == nil {
			p.targets = targets
			return p, nil
		}
	}
	if err != nil {
		return p, fmt.Errorf("Homebrew cleanup preview failed; not activating cleanup. %w", err)
	}
	return p, errors.New("Homebrew cleanup preview failed; not activating cleanup.")
}

func (s snapshot) brewPreview() (brewPlan, error) {
	if s.system != "Darwin" {
		return brewPlan{}, nil
	}
	ctx, err := s.brewContext()
	if err != nil {
		return brewPlan{}, err
	}
	defer os.Remove(ctx.file)
	switch ctx.layout {
	case "fresh":
		fmt.Fprintln(s.r.out, "Fresh Homebrew prefix; nix-homebrew will install it during activation.")
		fmt.Fprintln(s.r.out, "No existing Homebrew packages or preferences to preview.")
		// In particular, no pre-existing MAS apps are approved for removal.
		return brewPlan{prefix: ctx.prefix}, nil
	case "existing":
		fmt.Fprintln(s.r.out, "Existing official Homebrew prefix will be adopted by nix-homebrew (implementation replaced; packages retained).")
	case "managed":
	default:
		return brewPlan{}, fmt.Errorf("Unexpected Homebrew layout: %s", ctx.layout)
	}
	fmt.Fprintln(s.r.out, presentation.Heading(s.r.out, "Homebrew cleanup preview (no packages or preferences removed):"))
	return ctx.plan()
}

// Activation installs/upgrades only. Recheck the approved removal set using
// the newly installed locked Brew and taps, immediately before forced cleanup.
// It may shrink (an installed dependency can now be needed, or an old tap
// backed up), but no new removal is allowed. Bundle has no transaction tying
// the two invocations together: do not run another Brew concurrently.
func (s snapshot) brewCleanup(approved brewPlan) error {
	if s.system != "Darwin" {
		return nil
	}
	stop := func(err error) error {
		return fmt.Errorf("System activation completed; Homebrew cleanup not performed. Run just diff and just switch again: %w", err)
	}
	ctx, err := s.brewContext()
	if err != nil {
		return stop(err)
	}
	defer os.Remove(ctx.file)
	if ctx.layout != "managed" || ctx.prefix != approved.prefix {
		return stop(errors.New("Homebrew prefix changed or was not initialized"))
	}
	// Do not remove anything if activation did not satisfy the declarations.
	if err = ctx.run([]string{"bundle", "check", "--file=" + ctx.file, "--no-upgrade"}, s.r.out, s.r.stderr); err != nil {
		return stop(err)
	}
	fmt.Fprintln(s.r.out, presentation.Heading(s.r.out, "Rechecking Homebrew cleanup after installation:"))
	current, err := ctx.plan()
	if err != nil {
		return stop(err)
	}
	for target := range current.targets {
		if _, ok := approved.targets[target]; !ok {
			return stop(fmt.Errorf("unapproved removal: %s %s", target.kind, target.name))
		}
	}
	// Keep Bundle's package-level trust reset, dependency protections and
	// native zap behavior. Never permit its implicit autoremove side effects.
	if err = ctx.run(append(ctx.cleanupArgs(), "--force", "--zap"), s.r.out, s.r.stderr); err != nil {
		return fmt.Errorf("Homebrew cleanup may be incomplete: %w", err)
	}
	return nil
}
