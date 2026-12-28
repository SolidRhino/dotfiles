// Package presentation provides lightweight terminal-only styling.
// It never filters, buffers or reformats command protocols.
package presentation

import (
	"fmt"
	"io"
	"os"

	term "github.com/charmbracelet/x/term"
)

type Style struct {
	Interactive bool
	Color       bool
}

func ForWriter(w io.Writer) Style {
	f, ok := w.(*os.File)
	return FromTerminal(ok && term.IsTerminal(f.Fd()))
}

// FromTerminal also respects explicit no-color and CI environments.
// Interactive formatting and color are separate so a no-color terminal
// still benefits from readable sections and aligned columns.
func FromTerminal(tty bool) Style {
	interactive := tty && os.Getenv("TERM") != "dumb" && os.Getenv("CI") == ""
	_, noColor := os.LookupEnv("NO_COLOR")
	return Style{Interactive: interactive, Color: interactive && !noColor}
}

func (s Style) Paint(code, text string) string {
	if !s.Color || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s Style) Heading(text string) string { return s.Paint("1;95", text) }
func (s Style) Accent(text string) string  { return s.Paint("1;96", text) }
func (s Style) Success(text string) string { return s.Paint("1;92", text) }
func (s Style) Warning(text string) string { return s.Paint("1;93", text) }
func (s Style) Error(text string) string   { return s.Paint("1;91", text) }

func (s Style) Status(level string) string {
	label := fmt.Sprintf("%-5s", level)
	switch level {
	case "OK":
		return s.Success(label)
	case "WARN":
		return s.Warning(label)
	case "FAIL", "ERROR":
		return s.Error(label)
	case "INFO":
		return s.Accent(label)
	default:
		return label
	}
}

func Heading(w io.Writer, text string) string { return ForWriter(w).Heading(text) }
