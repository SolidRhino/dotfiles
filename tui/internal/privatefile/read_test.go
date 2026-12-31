package privatefile

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCheckPathRejectsChangedEntryOrAncestor(t *testing.T) {
	for _, kind := range []string{"entry", "symlink", "hardlink", "ancestor"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			repoPath := filepath.Join(base, "repo")
			state := filepath.Join(base, "state")
			for _, path := range []string{repoPath, state} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			repo, err := os.Stat(repoPath)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(state, "fixture")
			if err := os.WriteFile(path, []byte("inert fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			parent, err := openParent(repo, path)
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			var snapshot unix.Stat_t
			if err := unix.Fstatat(int(parent.Fd()), filepath.Base(path), &snapshot, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				t.Fatal(err)
			}
			if !checkPath(repo, path, parent, &snapshot) {
				t.Fatal("unchanged directory entry rejected")
			}
			switch kind {
			case "entry", "symlink":
				original := filepath.Join(state, "original")
				if err := os.Rename(path, original); err != nil {
					t.Fatal(err)
				}
				if kind == "entry" {
					err = os.WriteFile(path, []byte("inert replacement"), 0600)
				} else {
					err = os.Symlink(original, path)
				}
			case "hardlink":
				err = os.Link(path, filepath.Join(repoPath, "alias"))
			case "ancestor":
				moved := filepath.Join(repoPath, "moved")
				if err := os.Rename(state, moved); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink(moved, state)
			}
			if err != nil {
				t.Fatal(err)
			}
			if checkPath(repo, path, parent, &snapshot) {
				t.Fatalf("changed %s accepted", kind)
			}
		})
	}
}
