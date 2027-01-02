package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
	tea "github.com/charmbracelet/bubbletea"
)

type entry struct {
	title, detail, action string
	confirm               bool
}
type commandKind uint8

const (
	personalCommand commandKind = iota
	systemCommand
)

type section struct {
	title, detail string
	kind          commandKind
	entries       []entry
}

var sections = []section{
	{"Configuration", "Manage your local identity and declared applications.", personalCommand, []entry{
		{"Machine overview", "Local host, platform, personal file and encrypted backups", "machines", false},
		{"Edit personal configuration", "Edit identity and app inventory; validate without Git plaintext", "edit", true},
		{"Initialize personal configuration", "Create a new private draft; never overwrite or activate", "init", true},
		{"Declared app inventory", "Show Homebrew, Setapp and App Store declarations", "apps", false},
	}},
	{"Backup & Recovery", "Protect and restore encrypted configuration and Firefox exports.", personalCommand, []entry{
		{"Key status and public recipient", "Show only the public key, never the private key", "key-status", false},
		{"Generate local key", "Create an age key outside Git; never replace one", "key-generate", true},
		{"Import recovery key", "Import from a local private file; no password manager dependency", "key-import", true},
		{"Encrypt personal configuration", "Save a whole-file encrypted backup under a neutral label", "encrypt", true},
		{"Verify encrypted backup", "Decrypt and validate privately, then compare with the local file", "verify", false},
		{"Restore encrypted backup", "Validate before replacing the local file; no activation", "restore", true},
		{"Back up Firefox add-on settings", "Encrypt browser add-on exports separately from identity", "firefox-backup", true},
		{"Guided Firefox add-on backup", "Recognize native exports in one private folder and encrypt together", "firefox-guided-backup", true},
		{"Update Firefox add-on backup", "Replace one encrypted export and keep all other entries", "firefox-update", true},
		{"Restore Firefox add-on settings", "Restore private exports for import in Firefox", "firefox-restore", true},
	}},
	{"System", "Build, preview, activate and diagnose your system.", systemCommand, []entry{
		{"Check configuration", "Lint and evaluate the public fixture", "check", false},
		{"Sync from upstream", "Guarded fast-forward; report skipped or failed sync", "sync", true},
		{"Build", "Build only, without activating", "build", false},
		{"Preview changes", "Preview the locked build and Homebrew / Setapp / VS Code changes", "diff", false},
		{"Activate local configuration", "Review the selected source and macOS app cleanup, then confirm activation", "switch", false},
		{"Diagnostics", "Read-only diagnostics", "doctor", false},
		{"Locked inputs", "Review pinned versions", "inputs", false},
		{"Update inputs", "Refresh local lockfile; does not push", "update", true},
		{"Collect garbage", "Delete old generations, keeping five", "clean", true},
		{"Git status", "Review local changes; no automatic commit or push", "git-status", false},
	}},
}

type model struct {
	root          string
	self          string
	group, cursor int
	confirm       bool
	status        string
	summary       statusSummary
	style         presentation.Style
	width, height int
	backupChoices []string
	backupCursor  int
	backupLabel   string
}

type statusSummary struct{ personal, key, backups string }

func summary(root string) statusSummary {
	fileStatus := func(path string, err error) string {
		if err != nil {
			return "invalid path"
		}
		if _, err := os.Stat(path); err != nil {
			if os.IsNotExist(err) {
				return "missing"
			}
			return "unavailable"
		}
		return "present"
	}
	p, pe := personalPath(root)
	k, ke := keyPath(root)
	names, ne := listBackups(root)
	backups := "unavailable"
	if ne == nil {
		backups = fmt.Sprint(len(names))
	}
	return statusSummary{fileStatus(p, pe), fileStatus(k, ke), backups}
}

type finished struct{ err error }

func (m model) Init() tea.Cmd { return nil }
func (m model) items() []entry {
	if m.group < 0 {
		out := make([]entry, 0, len(sections))
		for _, s := range sections {
			out = append(out, entry{title: s.title, detail: s.detail})
		}
		return out
	}
	return sections[m.group].entries
}
func (m model) launch(a entry) (tea.Model, tea.Cmd) {
	m.confirm = false
	args := []string{"--repo", m.root, "--action", a.action}
	if m.backupLabel != "" {
		args = append(args, "--backup", m.backupLabel)
	}
	m.backupLabel = ""
	m.status = ""
	cmd := exec.Command(m.self, args...)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return finished{err} })
}
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case finished:
		m.summary = summary(m.root)
		if msg.err != nil {
			m.status = "Action did not complete."
		} else {
			m.status = "Action completed."
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyMsg:
		k := msg.String()
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		if len(m.backupChoices) > 0 {
			switch k {
			case "q", "esc", "left", "h":
				m.backupChoices = nil
				m.status = "Cancelled; nothing applied."
			case "up", "k":
				if m.backupCursor > 0 {
					m.backupCursor--
				}
			case "down", "j":
				if m.backupCursor < len(m.backupChoices)-1 {
					m.backupCursor++
				}
			case "enter", "right", "l":
				m.backupLabel = m.backupChoices[m.backupCursor]
				m.backupChoices = nil
				a := m.items()[m.cursor]
				if a.confirm {
					m.confirm = true
				} else {
					return m.launch(a)
				}
			}
			return m, nil
		}
		if m.confirm {
			switch k {
			case "y", "Y":
				if m.confirmationFits() {
					return m.launch(m.items()[m.cursor])
				}
			case "n", "N", "esc", "q":
				m.confirm = false
				m.backupLabel = ""
				m.status = "Cancelled; nothing applied."
			}
			return m, nil
		}
		switch k {
		case "q", "esc", "left", "h":
			if m.group < 0 {
				return m, tea.Quit
			}
			m.cursor = m.group
			m.group = -1
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.items())-1 {
				m.cursor++
			}
		case "enter", "right", "l":
			if m.group < 0 {
				m.group = m.cursor
				m.cursor = 0
			} else {
				a := m.items()[m.cursor]
				if a.action == "verify" || a.action == "restore" {
					labels, err := listBackups(m.root)
					if err != nil {
						m.status = "Cannot list encrypted backups: " + err.Error()
					} else if len(labels) == 0 {
						m.status = "No encrypted backups found. Create one first."
					} else {
						m.backupChoices = labels
						m.backupCursor = 0
						m.status = ""
					}
					return m, nil
				}
				if a.confirm {
					m.confirm = true
				} else {
					return m.launch(a)
				}
			}
		}
	}
	return m, nil
}

type console struct {
	in  *bufio.Reader
	out io.Writer
}

func (c console) ask(message string) (string, error) {
	fmt.Fprint(c.out, presentation.ForWriter(c.out).Accent(message))
	s, err := c.in.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s), nil
}
func (c console) confirm(message string) bool {
	s, e := c.ask(message + " [y/N] ")
	return e == nil && strings.EqualFold(s, "y")
}

// The menu sections and CLI-only actions are the command registry. Parsing,
// help, and system dispatch use this same classification.
var cliOnlyCommands = []string{"fmt", "lint", "eval", "eval-nixos", "backup", "shell"}

type commandSpec struct {
	kind commandKind
	menu bool
}

func commandFor(name string) (commandSpec, bool) {
	for _, section := range sections {
		for _, action := range section.entries {
			if action.action == name {
				return commandSpec{kind: section.kind, menu: true}, true
			}
		}
	}
	for _, action := range cliOnlyCommands {
		if action == name {
			return commandSpec{kind: systemCommand}, true
		}
	}
	return commandSpec{}, false
}

func allowed(action string) bool {
	spec, ok := commandFor(action)
	return ok && spec.menu
}

func isSystemAction(name string) bool {
	spec, ok := commandFor(name)
	return ok && spec.kind == systemCommand
}

var errNotCheckoutRoot = errors.New("launch from the root of a dotfiles Git checkout")

func findRepo(raw string) (string, error) {
	root, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = root
	got, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(got)) != root {
		return "", errNotCheckoutRoot
	}
	for _, name := range []string{"justfile", "flake.nix", "identity.json", "scripts/personal-source.sh"} {
		if _, err = os.Stat(filepath.Join(root, name)); err != nil {
			return "", errors.New("not a compatible dotfiles checkout")
		}
	}
	return root, nil
}

type commandOptions struct {
	repo, action, backup string
	menu, help           bool
}

func usage(out io.Writer) {
	fmt.Fprintln(out, "Usage: dotfiles [--repo PATH] [COMMAND] [--backup LABEL]")
	fmt.Fprintln(out, "       With no command, open the interactive manager (or use tui).")
	for _, section := range sections {
		fmt.Fprintln(out, "\n"+presentation.Heading(out, section.title+":"))
		for _, action := range section.entries {
			fmt.Fprintf(out, "  %-17s %s\n", action.action, action.detail)
		}
	}
	fmt.Fprintln(out, "\nAdditional commands:", strings.Join(cliOnlyCommands, ", "))
}

func parseCommand(args []string, out io.Writer) (commandOptions, error) {
	var opts commandOptions
	var legacy string
	flags := flag.NewFlagSet("dotfiles", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.Usage = func() { usage(out) }
	flags.StringVar(&opts.repo, "repo", ".", "dotfiles checkout root")
	flags.StringVar(&legacy, "action", "", "run one menu action and return")
	flags.StringVar(&opts.backup, "backup", "", "backup label for verify or restore")
	parse := func(args []string) error {
		err := flags.Parse(args)
		if errors.Is(err, flag.ErrHelp) {
			opts.help = true
			return nil
		}
		return err
	}
	if err := parse(args); err != nil || opts.help {
		return opts, err
	}
	if flags.NArg() != 0 {
		opts.action = flags.Arg(0)
		// Subcommands can accept their options after the command too.
		if err := parse(flags.Args()[1:]); err != nil || opts.help {
			return opts, err
		}
		if flags.NArg() != 0 || legacy != "" {
			return opts, errors.New("expected exactly one command")
		}
	} else if legacy != "" {
		opts.action, opts.menu = legacy, true
	}
	if opts.action == "help" && !opts.menu {
		usage(out)
		opts.help = true
		return opts, nil
	}
	if opts.action == "tui" && !opts.menu {
		opts.action = ""
	}
	if opts.action != "" {
		spec, ok := commandFor(opts.action)
		if !ok || (opts.menu && !spec.menu) {
			return opts, errors.New("unknown command: " + opts.action)
		}
	}
	if opts.backup != "" && opts.action != "verify" && opts.action != "restore" {
		return opts, errors.New("--backup is only for verify and restore")
	}
	return opts, nil
}

func main() {
	if handled, err := internalCommand(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	opts, err := parseCommand(os.Args[1:], os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if opts.help {
		return
	}
	root, err := findRepo(opts.repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if opts.action != "" {
		c := console{bufio.NewReader(os.Stdin), os.Stdout}
		err = runActionMode(root, opts.action, opts.backup, c, opts.menu)
		if err != nil {
			fmt.Fprintln(os.Stderr, presentation.ForWriter(os.Stderr).Error("Error:"), err)
		}
		if opts.menu {
			_, _ = c.ask("\nPress Enter to return to the menu… ")
		}
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() > 0 {
				os.Exit(exitErr.ExitCode())
			}
			os.Exit(1)
		}
		return
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if _, err = tea.NewProgram(model{root: root, self: self, group: -1, summary: summary(root), style: presentation.ForWriter(os.Stdout)}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
