package main

import (
	"fmt"
	"io"

	"github.com/SolidRhino/dotfiles/tui/internal/firefoxaddons"
	"github.com/SolidRhino/dotfiles/tui/internal/firefoxdoctor"
	"github.com/SolidRhino/dotfiles/tui/internal/lockgroups"
	"github.com/SolidRhino/dotfiles/tui/internal/personal"
	"github.com/SolidRhino/dotfiles/tui/internal/setapp"
	"github.com/SolidRhino/dotfiles/tui/internal/vscode"
)

// Internal helpers are invoked from an exact locked source by the system
// manager and CI. They intentionally don't need a Git checkout or personal
// configuration; each helper validates its own explicit arguments.
func internalCommand(args []string, in io.Reader, out, stderr io.Writer) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "_setapp":
		return true, setapp.Run(args[1:], in, out, stderr)
	case "_vscode":
		return true, vscode.Run(args[1:], in, out, stderr)
	case "_firefox-addons":
		return true, firefoxaddons.Run(args[1:], in, out, stderr)
	case "_firefox-doctor":
		return true, firefoxdoctor.Run(args[1:], in, out, stderr)
	case "_validate-personal":
		return true, personal.Run(args[1:], in, out, stderr)
	case "_lock-group":
		return true, lockgroups.Run(args[1:], in, out, stderr)
	default:
		if len(args[0]) > 0 && args[0][0] == '_' {
			return true, fmt.Errorf("unknown internal command: %s", args[0])
		}
		return false, nil
	}
}
