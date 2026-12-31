package personal

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path string, mode os.FileMode, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func dirs(t *testing.T) (repo, state, input string) {
	t.Helper()
	base := t.TempDir()
	repo = filepath.Join(base, "repo")
	state = filepath.Join(base, "state")
	for _, dir := range []string{repo, state} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	input = filepath.Join(state, "private.json")
	put(t, input, 0600, fixture)
	return
}

func invoke(t *testing.T, args ...string) error {
	t.Helper()
	var out, stderr bytes.Buffer
	err := Run(args, nil, &out, &stderr)
	if out.Len() != 0 || stderr.Len() != 0 {
		t.Fatal("validator printed plaintext or path")
	}
	if err != nil && (strings.Contains(err.Error(), "DO-NOT-PRINT") || strings.Contains(err.Error(), "private.json")) {
		t.Fatal("validator error exposed private content or path")
	}
	return err
}

func TestRunWritesOnlyPrivateCanonicalOutput(t *testing.T) {
	repo, state, input := dirs(t)
	output := filepath.Join(state, "normalized.json")
	if err := invoke(t, input, repo, "fixture-user", "Linux", output); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(output)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("output mode is not private: %v", err)
	}
	got, err := os.ReadFile(output)
	if err != nil || string(got) != golden {
		t.Fatal("output not canonical")
	}
	raw, err := os.ReadFile(input)
	if err != nil || string(raw) != fixture {
		t.Fatal("input was changed")
	}
	if err := invoke(t, input, repo, "fixture-user", "Linux", output); err == nil {
		t.Fatal("overwriting output accepted")
	}
}

func TestRunPrivateFileChecks(t *testing.T) {
	for _, kind := range []string{"repo", "repo-symlink", "private-symlink", "insecure-mode", "hardlink", "directory", "missing", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			repo, state, input := dirs(t)
			switch kind {
			case "repo":
				input = filepath.Join(repo, "secret.json")
				put(t, input, 0600, fixture)
			case "repo-symlink":
				target := filepath.Join(repo, "secret.json")
				put(t, target, 0600, fixture)
				input = filepath.Join(state, "link")
				if err := os.Symlink(target, input); err != nil {
					t.Fatal(err)
				}
			case "private-symlink":
				link := filepath.Join(state, "link")
				if err := os.Symlink(input, link); err != nil {
					t.Fatal(err)
				}
				input = link
			case "insecure-mode":
				if err := os.Chmod(input, 0644); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(input, filepath.Join(repo, "alias")); err != nil {
					t.Fatal(err)
				}
			case "directory":
				input = state
			case "missing":
				input = filepath.Join(state, "missing")
			case "malformed":
				put(t, input, 0600, `{"profile":"DO-NOT-PRINT"}`)
			}
			output := filepath.Join(state, "normalized.json")
			if err := invoke(t, input, repo, "fixture-user", "Linux", output); err == nil {
				t.Fatalf("accepted unsafe %s input", kind)
			}
			if _, err := os.Lstat(output); !os.IsNotExist(err) {
				t.Fatal("invalid input wrote output")
			}
		})
	}
	// Ancestor directory aliases remain valid, including /var -> /private/var.
	repo, state, input := dirs(t)
	link := filepath.Join(filepath.Dir(state), "link")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	if err := invoke(t, filepath.Join(link, filepath.Base(input)), repo, "fixture-user", "Linux", filepath.Join(state, "normalized.json")); err != nil {
		t.Fatal(err)
	}
}

func TestRunUnsafeOutputRejected(t *testing.T) {
	for _, kind := range []string{"input", "repo", "repo-symlink", "existing", "symlink", "world-writable-dir"} {
		t.Run(kind, func(t *testing.T) {
			repo, state, input := dirs(t)
			output := filepath.Join(state, "output")
			switch kind {
			case "input":
				output = input
			case "repo":
				output = filepath.Join(repo, "output")
			case "repo-symlink":
				link := filepath.Join(state, "repo-link")
				if err := os.Symlink(repo, link); err != nil {
					t.Fatal(err)
				}
				output = filepath.Join(link, "output")
			case "existing":
				put(t, output, 0600, "keep")
			case "symlink":
				target := filepath.Join(state, "target")
				put(t, target, 0600, "keep")
				if err := os.Symlink(target, output); err != nil {
					t.Fatal(err)
				}
			case "world-writable-dir":
				dir := filepath.Join(state, "unsafe")
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0777); err != nil {
					t.Fatal(err)
				}
				output = filepath.Join(dir, "output")
			}
			if err := invoke(t, input, repo, "fixture-user", "Linux", output); err == nil {
				t.Fatalf("unsafe %s output accepted", kind)
			}
			switch kind {
			case "input":
				if got, err := os.ReadFile(input); err != nil || string(got) != fixture {
					t.Fatal("input changed")
				}
			case "existing", "symlink":
				if got, err := os.ReadFile(output); err != nil || string(got) != "keep" {
					t.Fatal("pre-existing output changed")
				}
			default:
				if _, err := os.Lstat(output); !os.IsNotExist(err) {
					t.Fatal("unsafe output created")
				}
			}
		})
	}
}

func TestRunDarwinHostname(t *testing.T) {
	repo, state, input := dirs(t)
	bin := filepath.Join(state, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bin, "scutil")
	put(t, path, 0700, "#!"+sh+"\n[ \"$*\" = \"--get LocalHostName\" ] || exit 1\nprintf 'fixture-host\\n'\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := invoke(t, input, repo, "fixture-user", "Darwin", filepath.Join(state, "ok")); err != nil {
		t.Fatal(err)
	}
	put(t, path, 0700, "#!"+sh+"\nprintf 'other-host\\n'\n")
	if err := invoke(t, input, repo, "fixture-user", "Darwin", filepath.Join(state, "bad")); err == nil {
		t.Fatal("wrong LocalHostName accepted")
	}
	if err := invoke(t, input, repo, "fixture-user", "Darwin"); err == nil {
		t.Fatal("wrong argument count accepted")
	}
}
