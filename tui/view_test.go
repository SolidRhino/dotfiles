package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
)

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
