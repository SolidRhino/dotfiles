package rebuild

import (
	"io"
	"strings"
	"testing"
)

func TestSwitchWithoutPreviewContinuesAfterSyncFailure(t *testing.T) {
	f := makeFixture(t)
	f.system = "Linux"
	f.arch = "aarch64"
	f.failAt = "sync"
	f.r.tty = func(io.Reader) bool { return true }
	if err := f.r.run("switch"); err != nil {
		t.Fatal(err)
	}
	f.requireCalls("sync", "source", "nh-switch-dry", "nh-switch")
	if !strings.Contains(f.stderr.String(), "evaluating the local tree") {
		t.Fatal("missing failed sync preflight warning")
	}
}
