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
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type entry struct {
	title, detail, action string
	confirm               bool
}
type section struct {
	title   string
	entries []entry
}

var sections = []section{
	{"Configuration", []entry{
		{"Machine overview", "Local host, platform, personal file and encrypted backups", "machines", false},
		{"Edit personal configuration", "Edit identity and app inventory; validate without Git plaintext", "edit", true},
		{"Declared app inventory", "Show Homebrew, Setapp and App Store declarations", "apps", false},
	}},
	{"Backup & Recovery", []entry{
		{"Key status and public recipient", "Show only the public key, never the private key", "key-status", false},
		{"Generate local key", "Create an age key outside Git; never replace one", "key-generate", true},
		{"Import recovery key", "Import from a local private file; no password manager dependency", "key-import", true},
		{"Encrypt personal configuration", "Save a whole-file encrypted backup under a neutral label", "encrypt", true},
		{"Verify encrypted backup", "Decrypt privately and compare with the current local file", "verify", false},
		{"Restore encrypted backup", "Validate before replacing the local file; no activation", "restore", true},
		{"Back up Firefox add-on settings", "Encrypt browser add-on exports separately from identity", "firefox-backup", true},
		{"Restore Firefox add-on settings", "Restore private exports for import in Firefox", "firefox-restore", true},
	}},
	{"System", []entry{
		{"Check configuration", "Lint and evaluate the public fixture", "check", false},
		{"Sync from upstream", "Existing guarded fast-forward", "sync", true},
		{"Build", "Build only, without activating", "build", false},
		{"Preview changes", "Preview the locked build and Homebrew / Setapp / VS Code changes", "diff", false},
		{"Activate local configuration", "Previewed activation with safety confirmations", "switch", true},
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
	summary       string
	width, height int
	backupChoices []string
	backupCursor  int
	backupLabel   string
}

func summary(root string) string {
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
	return fmt.Sprintf("Personal: %s  |  Age key: %s  |  Backups: %s", fileStatus(p, pe), fileStatus(k, ke), backups)
}

type finished struct{ err error }

func (m model) Init() tea.Cmd { return nil }
func (m model) items() []entry {
	if m.group < 0 {
		out := make([]entry, 0, len(sections))
		for _, s := range sections {
			out = append(out, entry{title: s.title})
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
				return m.launch(m.items()[m.cursor])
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
func (m model) View() string {
	var b strings.Builder
	label := "Main menu"
	if m.group >= 0 {
		label = sections[m.group].title
	}
	items := m.items()
	cursor := m.cursor
	picking := len(m.backupChoices) > 0
	if picking {
		label = items[m.cursor].title + " — choose a backup"
		items = make([]entry, 0, len(m.backupChoices))
		for _, name := range m.backupChoices {
			items = append(items, entry{title: name})
		}
		cursor = m.backupCursor
	}
	fmt.Fprintf(&b, "\n  DOTFILES MANAGER  |  %s/%s\n  %s\n  %s\n\n", runtime.GOOS, runtime.GOARCH, m.summary, label)
	max := len(items)
	if m.height > 0 && max > m.height-10 {
		max = m.height - 10
		if max < 1 {
			max = 1
		}
	}
	start := 0
	if cursor >= max {
		start = cursor - max + 1
	}
	for i := start; i < len(items) && i < start+max; i++ {
		mark := "  "
		if i == cursor {
			mark = "> "
		}
		fmt.Fprintf(&b, "  %s%s\n", mark, items[i].title)
	}
	if m.group >= 0 && !picking {
		fmt.Fprintf(&b, "\n  %s\n", items[m.cursor].detail)
	}
	if m.confirm {
		target := items[m.cursor].title
		if m.backupLabel != "" {
			target += " (" + m.backupLabel + ")"
		}
		fmt.Fprintf(&b, "\n  Confirm %s? [y/N]\n", target)
	} else if picking {
		fmt.Fprint(&b, "\n  ↑/↓ or j/k  Enter select  Esc cancel\n")
	} else {
		fmt.Fprint(&b, "\n  ↑/↓ or j/k  Enter select  Esc back  q quit\n")
	}
	if m.status != "" {
		fmt.Fprintf(&b, "  %s\n", m.status)
	}
	return b.String()
}

type console struct {
	in  *bufio.Reader
	out io.Writer
}

func (c console) ask(message string) (string, error) {
	fmt.Fprint(c.out, message)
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
func allowed(action string) bool {
	for _, s := range sections {
		for _, a := range s.entries {
			if a.action == action {
				return true
			}
		}
	}
	return false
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
	for _, name := range []string{"justfile", "flake.nix", "identity.json", "scripts/validate-personal.py"} {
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
		fmt.Fprintln(out, "\n"+section.title+":")
		for _, action := range section.entries {
			fmt.Fprintf(out, "  %-17s %s\n", action.action, action.detail)
		}
	}
	fmt.Fprintln(out, "\nAdditional commands: fmt, lint, eval, eval-nixos, backup, shell")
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
	if opts.action != "" && !allowed(opts.action) && (opts.menu || !isSystemAction(opts.action)) {
		return opts, errors.New("unknown command: " + opts.action)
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
		if opts.action == "sync" && errors.Is(err, errNotCheckoutRoot) {
			fmt.Fprintln(os.Stderr, "sync: not a git checkout, evaluating the local tree")
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if opts.action != "" {
		c := console{bufio.NewReader(os.Stdin), os.Stdout}
		err = runActionMode(root, opts.action, opts.backup, c, opts.menu)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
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
	if _, err = tea.NewProgram(model{root: root, self: self, group: -1, summary: summary(root)}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
