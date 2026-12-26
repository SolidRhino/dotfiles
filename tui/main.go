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
	{"Machines & identity", []entry{
		{"Machine overview", "Local host, platform, personal file and encrypted backups", "machines", false},
		{"Edit personal configuration", "Edit and validate local identity; no Git plaintext", "edit", true},
		{"Restore a machine", "Restore an encrypted backup; optionally bind to this host", "restore", true},
	}},
	{"SOPS / age", []entry{
		{"Key status and public recipient", "Show only the public key, never the private key", "key-status", false},
		{"Generate local key", "Create an age key outside Git; never replace one", "key-generate", true},
		{"Import recovery key", "Import from a local private file; no password manager dependency", "key-import", true},
		{"Encrypt personal configuration", "Save a whole-file encrypted backup under a neutral label", "encrypt", true},
		{"Verify encrypted backup", "Decrypt privately and compare with the current local file", "verify", false},
		{"Restore encrypted backup", "Validate before replacing the local file; no activation", "restore", true},
	}},
	{"Applications", []entry{
		{"Declared app inventory", "Show Homebrew, Setapp and App Store declarations", "apps", false},
		{"Edit app inventory", "Edit local lists, validate, then preview changes separately", "edit", true},
		{"Preview installation and removal", "Existing Homebrew / Setapp / VS Code safety preview", "diff", false},
	}},
	{"System & updates", []entry{
		{"Check configuration", "Lint and evaluate the public fixture", "check", false},
		{"Sync from upstream", "Existing guarded fast-forward", "sync", true},
		{"Build", "Build only, without activating", "build", false},
		{"Preview changes", "Record the exact locked source and inventory preview", "diff", false},
		{"Activate local configuration", "Existing just switch and its safety confirmations", "switch", true},
		{"Diagnostics", "Existing read-only doctor", "doctor", false},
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
	cmd := exec.Command(m.self, "--repo", m.root, "--action", a.action)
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
		if m.confirm {
			switch k {
			case "y", "Y":
				return m.launch(m.items()[m.cursor])
			case "n", "N", "esc", "q":
				m.confirm = false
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
	fmt.Fprintf(&b, "\n  DOTFILES MANAGER  |  %s/%s\n  %s\n  %s\n\n", runtime.GOOS, runtime.GOARCH, m.summary, label)
	items := m.items()
	max := len(items)
	if m.height > 0 && max > m.height-10 {
		max = m.height - 10
		if max < 1 {
			max = 1
		}
	}
	start := 0
	if m.cursor >= max {
		start = m.cursor - max + 1
	}
	for i := start; i < len(items) && i < start+max; i++ {
		mark := "  "
		if i == m.cursor {
			mark = "> "
		}
		fmt.Fprintf(&b, "  %s%s\n", mark, items[i].title)
	}
	if m.group >= 0 {
		fmt.Fprintf(&b, "\n  %s\n", items[m.cursor].detail)
	}
	if m.confirm {
		fmt.Fprintf(&b, "\n  Confirm %s? [y/N]\n", items[m.cursor].title)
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
		return "", errors.New("launch from the root of a dotfiles Git checkout")
	}
	for _, name := range []string{"justfile", "flake.nix", "identity.json", "scripts/validate-personal.py"} {
		if _, err = os.Stat(filepath.Join(root, name)); err != nil {
			return "", errors.New("not a compatible dotfiles checkout")
		}
	}
	return root, nil
}
func main() {
	repo := flag.String("repo", ".", "dotfiles checkout root")
	action := flag.String("action", "", "run one action and return")
	flag.Parse()
	root, err := findRepo(*repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *action != "" {
		if !allowed(*action) {
			fmt.Fprintln(os.Stderr, "Unknown action")
			os.Exit(2)
		}
		c := console{bufio.NewReader(os.Stdin), os.Stdout}
		err = runAction(root, *action, c)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		_, _ = c.ask("\nPress Enter to return to the menu… ")
		if err != nil {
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
