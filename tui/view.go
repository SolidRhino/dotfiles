package main

import (
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"
)

// wrap splits the fixed English UI text (and neutral ASCII backup labels)
// before styling, so escape sequences do not affect the layout.
func wrap(text string, width int) []string {
	if width < 1 {
		width = 1
	}
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > width {
			lines = append(lines, line)
			line = ""
		}
		runes := []rune(word)
		for len(runes) > width {
			lines = append(lines, string(runes[:width]))
			runes = runes[width:]
		}
		if line != "" {
			line += " "
		}
		line += string(runes)
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func (m model) viewWidth() int {
	width := m.width
	if width <= 0 {
		width = 80
	}
	// Keep a compact left-aligned frame in very wide terminals.
	return min(width, 92)
}

func (m model) confirmationPrompt() string {
	target := m.items()[m.cursor].title
	if m.backupLabel != "" {
		target += " (" + m.backupLabel + ")"
	}
	return "Confirm " + target + "?"
}

const confirmationControls = "[y/N]"

func (m model) compactConfirmationLines() []string {
	width := m.viewWidth()
	lines := wrap(m.confirmationPrompt(), width)
	return append(lines, wrap(confirmationControls, width)...)
}

func (m model) confirmationFits() bool {
	return m.width >= len(confirmationControls) && m.height > 0 && len(m.compactConfirmationLines()) <= m.height
}

// When even the full-width prompt cannot fit, keep cancellation available and
// require a resize before accepting confirmation of a potentially hidden target.
func (m model) compactConfirmationView() string {
	lines := m.compactConfirmationLines()
	if !m.confirmationFits() {
		width := m.viewWidth()
		cancel := wrap("[N] Cancel", width)
		lines = append(wrap("Resize to confirm", width), cancel...)
		if m.height > 0 && len(lines) > m.height {
			lines = cancel
		}
		if m.height > 0 && len(lines) > m.height {
			lines = []string{"N"}
		}
	}
	for i, line := range lines {
		lines[i] = m.style.Warning(line)
	}
	return strings.Join(lines, "\n")
}

func (m model) View() string {
	if m.confirm && !m.confirmationFits() {
		return m.compactConfirmationView()
	}
	width := m.viewWidth()
	indent := "  "
	if width < 20 {
		indent = ""
	}
	contentWidth := max(1, width-len(indent))
	s := m.style
	heading := "DOTFILES MANAGER"
	platform := runtime.GOOS + "/" + runtime.GOARCH
	header := []string{}
	appendWrapped := func(dst *[]string, text string, paint func(string) string) {
		for _, line := range wrap(text, contentWidth) {
			*dst = append(*dst, indent+paint(line))
		}
	}
	plain := func(v string) string { return v }
	appendWrapped(&header, heading+"  |  "+platform, s.Heading)

	// A status strip becomes three readable rows on narrow terminals.
	statuses := []struct{ label, value string }{
		{"Personal", m.summary.personal},
		{"Age key", m.summary.key},
		{"Backups", m.summary.backups},
	}
	var badgeText []string
	var badges []string
	for _, status := range statuses {
		value := status.value
		if value == "" {
			value = "unknown"
		}
		paint := s.Accent
		switch value {
		case "present":
			paint = s.Success
		case "missing", "unknown", "invalid path", "unavailable":
			paint = s.Warning
		}
		badgeText = append(badgeText, status.label+": "+value)
		badges = append(badges, status.label+": "+paint(value))
	}
	if utf8.RuneCountInString(strings.Join(badgeText, "  |  ")) <= contentWidth {
		header = append(header, indent+strings.Join(badges, "  |  "))
	} else {
		for _, text := range badgeText {
			appendWrapped(&header, text, plain)
		}
	}

	items := m.items()
	cursor := m.cursor
	label := "Main menu"
	if m.group >= 0 {
		label += " / " + sections[m.group].title
	}
	picking := len(m.backupChoices) > 0
	if picking {
		label = items[m.cursor].title + " / Choose a backup"
		items = make([]entry, 0, len(m.backupChoices))
		for _, name := range m.backupChoices {
			items = append(items, entry{title: name})
		}
		cursor = m.backupCursor
	}
	header = append(header, indent+strings.Repeat("─", contentWidth))
	appendWrapped(&header, fmt.Sprintf("%s  [%d/%d]", label, cursor+1, len(items)), s.Accent)

	details := []string{}
	if !picking {
		appendWrapped(&details, items[cursor].detail, plain)
		if items[cursor].confirm {
			appendWrapped(&details, "Confirmation required", s.Warning)
		}
		if m.group >= 0 {
			appendWrapped(&details, "Command: just dotfiles "+items[cursor].action, s.Accent)
		}
	}
	footer := []string{}
	if m.confirm {
		appendWrapped(&footer, m.confirmationPrompt()+" "+confirmationControls, s.Warning)
	} else if picking {
		appendWrapped(&footer, "↑/↓ or j/k  Enter select  Esc cancel", s.Accent)
	} else {
		appendWrapped(&footer, "↑/↓ or j/k  Enter select  Esc back  q quit", s.Accent)
	}
	if m.status != "" {
		paint := s.Success
		if m.status == "Action did not complete." {
			paint = s.Error
		} else if m.status != "Action completed." {
			paint = s.Warning
		}
		appendWrapped(&footer, m.status, paint)
	}

	// On larger terminals, show contextual guidance beside the menu. Small
	// terminals use the same content in a single-column layout.
	menuWidth := contentWidth
	var side []string
	if width >= 76 && m.height >= 14 && !picking {
		menuWidth = min(36, contentWidth/2)
		sideWidth := contentWidth - menuWidth - 3
		side = append(side, s.Heading("SELECTED"))
		for _, line := range wrap(items[cursor].title, sideWidth) {
			side = append(side, s.Accent(line))
		}
		side = append(side, "")
		side = append(side, wrap(items[cursor].detail, sideWidth)...)
		if items[cursor].confirm {
			side = append(side, s.Warning("Confirmation required"))
		}
		if m.group >= 0 {
			side = append(side, "")
			for _, line := range wrap("just dotfiles "+items[cursor].action, sideWidth) {
				side = append(side, s.Accent(line))
			}
		}
		if len(header)+len(side)+len(footer)+1 > m.height {
			side = nil
			menuWidth = contentWidth
		} else {
			details = nil
		}
	}

	// Scroll by visible rows, keeping the selected item and confirmation
	// visible. At tiny heights, omit optional header/detail before the menu.
	if m.height > 0 && len(header)+len(details)+len(footer)+3 > m.height {
		header = header[:1]
		details = nil
	}
	// A confirmation is more important than the surrounding menu and stale
	// status. Give it the entire viewport if even the minimal frame cannot fit.
	if m.confirm && m.height > 0 && len(header)+len(details)+len(footer)+2 > m.height {
		return m.compactConfirmationView()
	}
	maxRows := len(items)
	if m.height > 0 {
		maxRows = min(maxRows, max(1, m.height-len(header)-len(details)-len(footer)-1))
	}
	start := min(max(0, cursor-maxRows+1), max(0, len(items)-maxRows))
	rows := append([]string{}, header...)
	menuRows := min(maxRows, len(items)-start)
	for row := 0; row < max(menuRows, len(side)); row++ {
		left := ""
		paint := plain
		if row < menuRows {
			i := start + row
			mark := "  "
			if i == cursor {
				mark = "> "
				paint = s.Accent
			}
			title := items[i].title
			if items[i].confirm {
				title = "[!] " + title
			}
			available := max(1, menuWidth-len(mark))
			if runes := []rune(title); len(runes) > available {
				title = string(runes[:max(0, available-1)]) + "…"
			}
			left = mark + title
		}
		line := indent + paint(left)
		if len(side) > 0 {
			line += strings.Repeat(" ", max(0, menuWidth-utf8.RuneCountInString(left))) + " │ "
			if row < len(side) {
				line += side[row]
			}
		}
		rows = append(rows, line)
	}
	rows = append(rows, indent+strings.Repeat("─", contentWidth))
	rows = append(rows, details...)
	rows = append(rows, footer...)
	return strings.Join(rows, "\n")
}
