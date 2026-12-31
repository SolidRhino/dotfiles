package personal

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/SolidRhino/dotfiles/tui/internal/privatefile"
)

func resolved(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func owner(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid())
}

// Compare physical identity, including on case-insensitive macOS volumes.
// Never trust string prefixes, relative paths or a failed directory check.
func outside(repo os.FileInfo, path string) bool {
	for {
		info, err := os.Stat(path)
		if err == nil && os.SameFile(repo, info) {
			return false
		}
		if err != nil && !os.IsNotExist(err) {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}

func readPrivate(repo os.FileInfo, path string) ([]byte, error) {
	data, err := privatefile.Read(repo, path)
	if err != nil {
		return nil, invalid("could not read private file: " + err.Error())
	}
	return data, nil
}

// The normalized output is a new file in the caller's private temporary
// directory. Never follow or overwrite a pre-existing output (including the
// input), and never place normalized plaintext inside a checkout.
func writePrivate(repo os.FileInfo, output string, data []byte) error {
	abs, err := filepath.Abs(output)
	if err != nil {
		return invalid("could not locate normalized output")
	}
	parent, err := resolved(filepath.Dir(abs))
	if err != nil || !outside(repo, parent) {
		return invalid("normalized output must be outside the Git checkout")
	}
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() || !owner(info) || info.Mode().Perm()&0022 != 0 {
		return invalid("normalized output requires an owner-controlled directory")
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return invalid("could not open normalized output directory")
	}
	defer dir.Close()
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return invalid("normalized output directory changed")
	}
	name := filepath.Base(abs)
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return invalid("could not create new private normalized output")
	}
	writeErr := f.Chmod(0600)
	if writeErr == nil {
		_, writeErr = f.Write(data)
	}
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = dir.Remove(name)
		return invalid("could not write normalized output")
	}
	return nil
}

// Run keeps the former helper's positional arguments:
// personal file, repository root, current username, operating system, output.
// The caller supplies username and system; Darwin obtains LocalHostName
// itself. No plaintext or file paths are printed.
func Run(args []string, _ io.Reader, _ io.Writer, _ io.Writer) error {
	if len(args) != 5 {
		return invalid("expected personal-file repo username system normalized-output")
	}
	repo, err := resolved(args[1])
	if err != nil {
		return invalid("could not resolve Git checkout")
	}
	info, err := os.Stat(repo)
	if err != nil || !info.IsDir() {
		return invalid("could not resolve Git checkout")
	}
	data, err := readPrivate(info, args[0])
	if err != nil {
		return err
	}
	var hostname string
	if args[3] == "Darwin" {
		raw, err := exec.Command("scutil", "--get", "LocalHostName").Output()
		if err != nil {
			return invalid("could not read LocalHostName")
		}
		hostname = strings.TrimSpace(string(raw))
	}
	normal, err := Validate(data, args[2], hostname, args[3], false)
	if err != nil {
		return err
	}
	return writePrivate(info, args[4], normal)
}
