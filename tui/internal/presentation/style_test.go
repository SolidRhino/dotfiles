package presentation

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestPlainOutputAndTerminalPreferences(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("CI", "")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	if x := ForWriter(&bytes.Buffer{}); x.Interactive || x.Color || x.Status("OK") != "OK   " {
		t.Fatalf("redirected output must stay plain: %+v", x)
	}
	if x := FromTerminal(true); !x.Interactive || !x.Color || !strings.Contains(x.Status("WARN"), "\x1b[1;93m") {
		t.Fatalf("terminal lost semantic colors: %+v", x)
	}
	t.Setenv("NO_COLOR", "1")
	if x := FromTerminal(true); !x.Interactive || x.Color || x.Status("FAIL") != "FAIL " {
		t.Fatalf("NO_COLOR must keep layout without escapes: %+v", x)
	}
	t.Setenv("CI", "true")
	if x := FromTerminal(true); x.Interactive || x.Color {
		t.Fatalf("CI should use plain output: %+v", x)
	}
	t.Setenv("CI", "")
	t.Setenv("TERM", "dumb")
	if x := FromTerminal(true); x.Interactive || x.Color {
		t.Fatalf("dumb terminal should use plain output: %+v", x)
	}
}
