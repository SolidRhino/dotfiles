package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
	tea "github.com/charmbracelet/bubbletea"
)

func TestSwitchMenuLaunchesPreviewWithoutEarlyConfirmation(t *testing.T) {
	m := model{group: 2, self: "dotfiles-manager", width: 96, height: 25}
	for i, item := range m.items() {
		if item.action != "switch" {
			continue
		}
		m.cursor = i
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		if cmd == nil || next.(model).confirm {
			t.Fatal("switch selection must launch the preview before asking for approval")
		}
		return
	}
	t.Fatal("switch action is missing from System menu")
}

func TestResponsiveView(t *testing.T) {
	for _, size := range []struct{ width, height int }{{96, 25}, {65, 20}, {35, 12}, {25, 10}} {
		for _, group := range []int{-1, 0, 1, 2} {
			m := model{group: group, width: size.width, height: size.height, summary: statusSummary{"present", "missing", "2"}}
			m.cursor = len(m.items()) - 1
			view := m.View()
			lines := strings.Split(view, "\n")
			if len(lines) > size.height {
				t.Errorf("viewport %dx%d overflow: %d rows", size.width, size.height, len(lines))
			}
			for _, line := range lines {
				if utf8.RuneCountInString(line) > size.width {
					t.Errorf("viewport %dx%d overflow: %q", size.width, size.height, line)
				}
			}
			if !strings.Contains(view, "> ") || strings.Contains(view, "\x1b[") {
				t.Fatal("selection must remain visible in plain mode")
			}
			if size.width >= 76 && !strings.Contains(view, "SELECTED") {
				t.Fatal("wide viewport lost selected-action panel")
			}
		}
	}
}

func TestConfirmationRemainsVisible(t *testing.T) {
	m := model{group: 1, cursor: 5, backupLabel: "macbook", confirm: true, width: 34, height: 12}
	view := m.View()
	flat := strings.Join(strings.Fields(view), " ")
	if !strings.Contains(flat, "Confirm Restore encrypted backup (macbook)? [y/N]") {
		t.Fatalf("confirmation lost from narrow display: %q", flat)
	}
	m.style = presentation.Style{Interactive: true, Color: true}
	if !strings.Contains(m.View(), "\x1b[1;93m") {
		t.Fatal("confirmation should use warning color")
	}
}

func TestLongBackupConfirmationFits(t *testing.T) {
	label := "abcdefghijklmnopqrstuvwxabcdefghijklmnopqrstuvwx"
	if len(label) != 48 || !labelPattern.MatchString(label) {
		t.Fatal("invalid maximum-length backup fixture")
	}
	for _, size := range []struct{ width, height int }{{25, 7}, {25, 8}, {34, 12}, {96, 25}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := model{group: 1, cursor: 5, backupLabel: label, confirm: true, status: "Action completed.", width: size.width, height: size.height}
			view := m.View()
			assertViewport(t, view, size.width, size.height)
			flat := strings.Join(strings.Fields(view), "")
			if !strings.Contains(flat, "ConfirmRestoreencryptedbackup("+label+")?[y/N]") {
				t.Fatalf("confirmation target or controls missing: %q", view)
			}
			if size.width >= 76 && !strings.Contains(view, "SELECTED") {
				t.Fatalf("wide confirmation lost selected-action panel: %q", view)
			}
			m.style = presentation.Style{Interactive: true, Color: true}
			if !strings.Contains(m.View(), "\x1b[1;93m") {
				t.Fatal("confirmation should retain warning color")
			}
		})
	}
}

func TestTinyConfirmationKeyboard(t *testing.T) {
	label := strings.Repeat("a", 48)
	m := model{group: 1, cursor: 5, backupChoices: []string{"abc", label}, self: "dotfiles-manager", width: 25, height: 7}
	step := func(msg tea.Msg) tea.Cmd {
		next, cmd := m.Update(msg)
		m = next.(model)
		return cmd // Never execute the action against real data.
	}
	step(tea.KeyMsg{Type: tea.KeyDown})
	if cmd := step(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || !m.confirm || m.backupLabel != label {
		t.Fatal("backup selection did not enter confirmation")
	}
	assertViewport(t, m.View(), 25, 7)
	if cmd := step(tea.KeyMsg{Type: tea.KeyEsc}); cmd != nil || m.confirm || m.backupLabel != "" {
		t.Fatal("compact confirmation cannot be cancelled")
	}
	m.confirm, m.backupLabel = true, label
	if cmd := step(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}); cmd == nil || m.confirm || m.backupLabel != "" {
		t.Fatal("compact confirmation cannot launch the selected action")
	}
}

func TestConfirmationTooSmallToRead(t *testing.T) {
	m := model{group: 1, cursor: 5, backupLabel: strings.Repeat("a", 48), confirm: true, self: "dotfiles-manager", width: 15, height: 5}
	view := m.View()
	assertViewport(t, view, 15, 5)
	flat := strings.Join(strings.Fields(view), " ")
	if !strings.Contains(flat, "Resize to confirm") || !strings.Contains(flat, "[N] Cancel") {
		t.Errorf("unreadable confirmation needs resize and cancel controls: %q", view)
	}
	yes := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
	next, cmd := m.Update(yes)
	if cmd != nil || !next.(model).confirm {
		t.Fatal("must not launch when the full target is not visible")
	}
	next, _ = m.Update(tea.WindowSizeMsg{Width: 25, Height: 8})
	next, cmd = next.Update(yes)
	if cmd == nil || next.(model).confirm {
		t.Fatal("resize should allow confirmation again")
	}
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if cmd != nil || next.(model).confirm || next.(model).backupLabel != "" {
		t.Fatal("must remain able to cancel at tiny size")
	}
}

func assertViewport(t *testing.T, view string, width, height int) {
	t.Helper()
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		t.Errorf("viewport %dx%d overflow: %d rows: %q", width, height, len(lines), view)
	}
	for _, line := range lines {
		if utf8.RuneCountInString(line) > width {
			t.Errorf("viewport %dx%d overflow: %q", width, height, line)
		}
	}
}

func TestConfirmationRequiresKnownReadableDimensions(t *testing.T) {
	for _, size := range []struct{ width, height int }{{4, 40}, {0, 40}, {80, 0}, {0, 0}, {-1, 40}, {80, -1}} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := model{group: 1, cursor: 5, backupLabel: "macbook", confirm: true, self: "dotfiles-manager", width: size.width, height: size.height}
			view := m.View()
			if size.width > 0 && size.height > 0 {
				assertViewport(t, view, size.width, size.height)
			}
			if strings.Contains(strings.Join(strings.Fields(view), ""), "[y/N]") || !strings.Contains(view, "[N]") {
				t.Errorf("must show cancellation without advertising confirmation: %q", view)
			}
			yes := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
			next, cmd := m.Update(yes)
			if cmd != nil || !next.(model).confirm {
				t.Error("must not confirm before dimensions permit readable controls")
			}
			next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
			if cmd != nil || next.(model).confirm || next.(model).backupLabel != "" {
				t.Error("cancellation must remain available")
			}
			next, _ = m.Update(tea.WindowSizeMsg{Width: 25, Height: 8})
			next, cmd = next.Update(yes)
			if cmd == nil || next.(model).confirm {
				t.Error("known readable dimensions should restore confirmation")
			}
		})
	}
}
