package setapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type fixture struct {
	home, applications, cli, log, db, user string
}

func makeDir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	f := fixture{
		home: filepath.Join(root, "home"), applications: filepath.Join(root, "Applications"),
		cli: filepath.Join(root, "setapp-cli"), log: filepath.Join(root, "log"),
	}
	account, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		t.Fatal(err)
	}
	f.user = account.Username
	makeDir(t, f.home)
	makeDir(t, f.applications)
	f.db = filepath.Join(f.home, "Library", "Application Support", "Setapp", "Default", "Databases", "Apps.sqlite")
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	// Inert executable. Use the actual interpreter path, including in the
	// Nix sandbox, and limit all filesystem changes to the test fixture.
	writeFile(t, f.cli, "#!"+bash+"\n"+`set -eu
test "$#" -eq 4
verb=$1
test "$2" = "--setapp-path"
test "$3" = "$FIXTURE_SETAPP"
name=$4
test "$name" != "--replace"
if read -r unused; then exit 90; fi
printf '%s %s\n' "$verb" "$name" >> "$FIXTURE_LOG"
if [[ "${FIXTURE_FAIL:-}" == "$verb" ]]; then exit 1; fi
if [[ "${FIXTURE_NOOP:-}" == "$verb" ]]; then exit 0; fi
target="$FIXTURE_APPS/Setapp/$name.app"
case "$verb" in
  install) mkdir "$target" ;;
  remove) rmdir "$target" ;;
  *) exit 2 ;;
esac
if [[ "${FIXTURE_DRIFT:-}" == "$verb" ]]; then mkdir "$FIXTURE_APPS/Setapp/Unexpected.app"; fi
if [[ "${FIXTURE_SIGNOUT:-}" == "$verb" ]]; then rm "$FIXTURE_DB"; fi
`, 0700)
	t.Setenv("HOME", f.home)
	t.Setenv("FIXTURE_APPS", f.applications)
	t.Setenv("FIXTURE_SETAPP", filepath.Join(f.applications, "Setapp.app"))
	t.Setenv("FIXTURE_LOG", f.log)
	t.Setenv("FIXTURE_DB", f.db)
	for _, key := range []string{"FIXTURE_FAIL", "FIXTURE_NOOP", "FIXTURE_DRIFT", "FIXTURE_SIGNOUT"} {
		t.Setenv(key, "")
	}
	return f
}

func (f fixture) signedIn(t *testing.T, apps ...string) {
	t.Helper()
	if os.Getuid() == 0 || os.Geteuid() == 0 {
		t.Skip("Setapp intentionally refuses root; ready tests require non-root")
	}
	makeDir(t, filepath.Join(f.applications, "Setapp.app"))
	makeDir(t, filepath.Dir(f.db))
	writeFile(t, f.db, "", 0600)
	makeDir(t, filepath.Join(f.applications, "Setapp"))
	for _, name := range apps {
		makeDir(t, f.managed(name))
	}
}

func (f fixture) managed(name string) string {
	return filepath.Join(f.applications, "Setapp", name+".app")
}

func (f fixture) args(mode, apps string) []string {
	return []string{mode, apps, "--user", f.user, "--applications", f.applications, "--cli", f.cli}
}

func runFixture(args []string, input string) (string, string, error) {
	var out, stderr bytes.Buffer
	err := Run(args, strings.NewReader(input), &out, &stderr)
	return out.String(), stderr.String(), err
}

func (f fixture) getPlan(t *testing.T, apps string) (plan, string) {
	t.Helper()
	out, stderr, err := runFixture(f.args("plan", apps), "")
	if err != nil || stderr != "" {
		t.Fatalf("plan failed: %v; %s; %s", err, out, stderr)
	}
	p, err := readApproved(strings.NewReader(out))
	if err != nil {
		t.Fatalf("invalid plan: %v; %s", err, out)
	}
	return p, out
}

func (f fixture) apply(t *testing.T, apps, approved string, success bool) string {
	t.Helper()
	out, stderr, err := runFixture(f.args("apply", apps), approved)
	if (err == nil) != success {
		t.Fatalf("apply success=%v: %v; %s; %s", success, err, out, stderr)
	}
	if err != nil {
		return err.Error()
	}
	return out
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("missing fixture path: %v", err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected fixture path: %s (%v)", path, err)
	}
}

func logText(t *testing.T, f fixture) string {
	t.Helper()
	b, err := os.ReadFile(f.log)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Equivalent to the previous Python end-to-end fixture, through the exported
// command entry point rather than directly calling the inventory helper.
func TestSetappLifecycle(t *testing.T) {
	f := newFixture(t)
	const desired = `["Keep","Needed App"]`
	p, approved := f.getPlan(t, desired)
	if p.Ready || p.Reason != "Setapp is not installed" {
		t.Fatal(p)
	}
	if out := f.apply(t, desired, approved, true); !strings.Contains(out, "skipped (Setapp is not installed)") {
		t.Fatal(out)
	}
	assertMissing(t, f.log)
	makeDir(t, filepath.Join(f.applications, "Setapp.app"))
	p, approved = f.getPlan(t, desired)
	if p.Ready || p.Reason != "Open Setapp and sign in first" {
		t.Fatal(p)
	}
	f.signedIn(t, "Keep", "Extra")
	// A plan approved while signed out remains skipped after activation.
	f.apply(t, desired, approved, true)
	assertMissing(t, f.log)
	unrelated := filepath.Join(f.applications, "Extra.app")
	makeDir(t, unrelated)
	p, approved = f.getPlan(t, desired)
	if !reflect.DeepEqual(p.Installed, []string{"extra", "keep"}) ||
		!reflect.DeepEqual(p.Install, []string{"Needed App"}) ||
		!reflect.DeepEqual(p.Remove, []string{"Extra"}) {
		t.Fatal(p)
	}
	assertMissing(t, f.log)
	makeDir(t, f.managed("New"))
	if err := f.apply(t, desired, approved, false); !strings.Contains(err, "inventory changed after preview") {
		t.Fatal(err)
	}
	assertMissing(t, f.log)
	if err := os.Remove(f.managed("New")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIXTURE_FAIL", "install")
	f.apply(t, desired, approved, false)
	if got := logText(t, f); got != "install Needed App\n" {
		t.Fatal(got)
	}
	assertExists(t, f.managed("Extra"))
	t.Setenv("FIXTURE_FAIL", "")
	if out := f.apply(t, desired, approved, true); !strings.Contains(out, "declared apps reconciled") {
		t.Fatal(out)
	}
	if got := logText(t, f); got != "install Needed App\ninstall Needed App\nremove Extra\n" {
		t.Fatal(got)
	}
	assertExists(t, unrelated)
	assertExists(t, f.managed("Needed App"))
	assertMissing(t, f.managed("Extra"))
	p, approved = f.getPlan(t, desired)
	if p.Install == nil || p.Remove == nil || len(p.Install)+len(p.Remove) != 0 {
		t.Fatal("expected JSON empty arrays", p)
	}
	before := logText(t, f)
	if out := f.apply(t, desired, approved, true); !strings.Contains(out, "already match") {
		t.Fatal(out)
	}
	if logText(t, f) != before {
		t.Fatal("idempotent apply called setapp-cli")
	}
	p, approved = f.getPlan(t, "[]")
	if !reflect.DeepEqual(p.Remove, []string{"Keep", "Needed App"}) {
		t.Fatal(p)
	}
	f.apply(t, "[]", approved, true)
	assertExists(t, unrelated)
	entries, err := os.ReadDir(filepath.Join(f.applications, "Setapp"))
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestMalformedDeclarations(t *testing.T) {
	f := newFixture(t)
	for _, bad := range []string{
		"", "null", "{}", "[] []", `["Keep","keep"]`, `["--replace"]`,
		`["Straße","STRASSE"]`, `["ﬀ","ff"]`, `["Σ","ς"]`, `["\u0000"]`,
		`["\u007f"]`, `["../x"]`, `[" leading"]`, `["trailing "]`,
		`["\u0085space"]`, `[""]`, `[null]`, `[false]`, `[12]`,
		`["\ud800"]`, `["\udc00"]`, `["\ud800\u0041"]`, "[\"\xff\"]",
	} {
		out, _, err := runFixture(f.args("plan", bad), "")
		if err == nil || out != "" {
			t.Errorf("accepted malformed declaration %q: %v; %s", bad, err, out)
		}
	}
	// Valid surrogate pairs and literal backslashes are different cases.
	for _, good := range []string{`[]`, `["\ud83d\ude03"]`, `["\\ud800"]`, `["A & B","Foo-Bar"]`} {
		if _, _, err := runFixture(f.args("plan", good), ""); err != nil {
			t.Errorf("rejected valid declaration %q: %v", good, err)
		}
	}
	assertMissing(t, f.log)
}

func TestMalformedOrTamperedApprovals(t *testing.T) {
	f := newFixture(t)
	f.signedIn(t, "Keep", "Extra")
	const desired = `["Keep"]`
	p, good := f.getPlan(t, desired)
	for _, bad := range []string{
		"", "null", "[]", "{}", `{"ready":null,"reason":"x"}`,
		`{"ready":false,"reason":null}`, `{"ready":false,"reason":"x","extra":0}`,
		`{"ready":true,"app":"x","installed":["extra"],"install":null,"remove":["Extra"]}`,
		`{"ready":true,"ready":false,"reason":"x"}`,
		`{"ready":true,"app":"x","installed":["extra"],"install":[],"remove":["Extra"],"extra":1}`,
		good + "null",
	} {
		if _, _, err := runFixture(f.args("apply", desired), bad); err == nil {
			t.Errorf("accepted malformed approval %q", bad)
		}
	}
	// A syntactically valid but modified plan must still fail the exact
	// comparison against a newly read live inventory.
	p.Remove = []string{"Unrelated"}
	raw, err := json.Marshal(p.jsonValue())
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, desired, string(raw), false)
	assertMissing(t, f.log)
	assertExists(t, f.managed("Extra"))
}

func TestInventoryScopeAndCasefold(t *testing.T) {
	f := newFixture(t)
	f.signedIn(t, "Straße")
	userApps := filepath.Join(f.home, "Applications")
	makeDir(t, filepath.Join(userApps, "Setapp", "Local.app"))
	makeDir(t, filepath.Join(f.applications, "Standalone.app"))
	// The declaration's capitalization is immaterial to presence, but the
	// removal uses the actual bundle name from the installed inventory.
	p, _ := f.getPlan(t, `["STRASSE","new"]`)
	if !reflect.DeepEqual(p.Installed, []string{"local", "strasse"}) ||
		!reflect.DeepEqual(p.Install, []string{"new"}) ||
		!reflect.DeepEqual(p.Remove, []string{"Local"}) {
		t.Fatal(p)
	}
	assertMissing(t, f.log)
	makeDir(t, filepath.Join(userApps, "Setapp", "STRASSE.app"))
	if _, _, err := runFixture(f.args("plan", "[]"), ""); err == nil {
		t.Fatal("duplicate casefolded bundle across directories accepted")
	}
	assertMissing(t, f.log)
}

func TestUserLocalSetapp(t *testing.T) {
	f := newFixture(t)
	f.applications = filepath.Join(f.home, "Applications")
	// Keep --applications separate from the user-local fallback.
	systemApps := filepath.Join(filepath.Dir(f.home), "System Applications")
	makeDir(t, systemApps)
	f.signedIn(t, "Keep")
	t.Setenv("FIXTURE_APPS", f.applications)
	t.Setenv("FIXTURE_SETAPP", filepath.Join(f.applications, "Setapp.app"))
	args := []string{"plan", `["Keep","Needed"]`, "--user", f.user, "--applications", systemApps, "--cli", f.cli}
	out, _, err := runFixture(args, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := readApproved(strings.NewReader(out))
	if err != nil || p.App != filepath.Join(f.applications, "Setapp.app") || !reflect.DeepEqual(p.Install, []string{"Needed"}) {
		t.Fatal(p, err)
	}
	assertMissing(t, f.log)
	args[0] = "apply"
	if out, _, err := runFixture(args, out); err != nil || !strings.Contains(out, "reconciled") {
		t.Fatal(out, err)
	}
	assertExists(t, f.managed("Needed"))
}

func TestRejectSymlinkAndNonDirectoryBundles(t *testing.T) {
	for _, kind := range []string{"directory-link", "app-link", "regular-file"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.signedIn(t)
			outside := filepath.Join(filepath.Dir(f.home), "outside")
			makeDir(t, outside)
			switch kind {
			case "directory-link":
				dir := filepath.Join(f.applications, "Setapp")
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, dir); err != nil {
					t.Fatal(err)
				}
			case "app-link":
				if err := os.Symlink(outside, f.managed("Linked")); err != nil {
					t.Fatal(err)
				}
			case "regular-file":
				writeFile(t, f.managed("Fake"), "", 0600)
			}
			if _, _, err := runFixture(f.args("plan", "[]"), ""); err == nil {
				t.Fatal("unexpected application entry accepted")
			}
			assertMissing(t, f.log)
			assertExists(t, outside)
		})
	}
}

func TestIdentityAndCLIRequired(t *testing.T) {
	f := newFixture(t)
	f.signedIn(t, "Keep", "Extra")
	args := f.args("plan", "[]")
	args[3] = "wrong-fixture-user"
	t.Setenv("USER", "wrong-fixture-user")
	if _, _, err := runFixture(args, ""); err == nil || !strings.Contains(err.Error(), wrongUser) {
		t.Fatal("wrong user accepted", err)
	}
	if err := checkUser(0, f.user); err == nil {
		t.Fatal("root accepted")
	}
	_, approved := f.getPlan(t, `["Keep"]`)
	if err := os.Chmod(f.cli, 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.apply(t, `["Keep"]`, approved, false); !strings.Contains(err, "setapp-cli missing") {
		t.Fatal(err)
	}
	assertMissing(t, f.log)
	assertExists(t, f.managed("Extra"))
}

func TestFailedOrDriftedInstallNeverRemoves(t *testing.T) {
	for _, kind := range []string{"noop", "drift", "signout"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.signedIn(t, "Keep", "Extra")
			const desired = `["Keep","Needed"]`
			_, approved := f.getPlan(t, desired)
			t.Setenv("FIXTURE_"+strings.ToUpper(kind), "install")
			var out, stderr bytes.Buffer
			// Exercise the exact command path using a test-only clock so
			// asynchronous failure doesn't add 30 seconds to the suite.
			err := run(f.args("apply", desired), strings.NewReader(approved), &out, &stderr,
				polling{attempts: 3, wait: func() {}})
			if err == nil {
				t.Fatal("unexpected successful apply")
			}
			if got := logText(t, f); got != "install Needed\n" {
				t.Fatal("a removal ran after failure", got)
			}
			assertExists(t, f.managed("Extra"))
		})
	}
}

func TestNoopRemovalAndCLIAbsence(t *testing.T) {
	f := newFixture(t)
	f.signedIn(t, "Keep", "Extra")
	const desired = `["Keep"]`
	_, approved := f.getPlan(t, desired)
	t.Setenv("FIXTURE_NOOP", "remove")
	var out, stderr bytes.Buffer
	err := run(f.args("apply", desired), strings.NewReader(approved), &out, &stderr,
		polling{attempts: 3, wait: func() {}})
	if err == nil || !strings.Contains(err.Error(), "did not reach expected inventory") {
		t.Fatal(err)
	}
	assertExists(t, f.managed("Extra"))
	// A matched plan does not require the CLI, even if it is absent.
	if err := os.Remove(f.cli); err != nil {
		t.Fatal(err)
	}
	const matched = `["Keep","Extra"]`
	_, approved = f.getPlan(t, matched)
	if output := f.apply(t, matched, approved, true); !strings.Contains(output, "already match") {
		t.Fatal(output)
	}
	if got := logText(t, f); got != "remove Extra\n" {
		t.Fatal(got)
	}
}

func TestRelativeCLIAndOversizeApproval(t *testing.T) {
	f := newFixture(t)
	f.signedIn(t, "Keep")
	t.Chdir(filepath.Dir(f.cli))
	args := f.args("plan", "[]")
	args[len(args)-1] = filepath.Base(f.cli)
	out, _, err := runFixture(args, "")
	if err != nil {
		t.Fatal(err)
	}
	args[0] = "apply"
	if output, _, err := runFixture(args, out); err != nil || !strings.Contains(output, "reconciled") {
		t.Fatal(output, err)
	}
	if _, _, err := runFixture(args, strings.Repeat(" ", (4<<20)+1)); err == nil {
		t.Fatal("oversized approval accepted")
	}
}

func TestOptionsAndJSONProtocol(t *testing.T) {
	f := newFixture(t)
	// Options may appear before or after positional args and support = syntax.
	args := []string{"--applications=" + f.applications, "plan", "--user", f.user, "[]", "--cli", f.cli}
	out, _, err := runFixture(args, "")
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(out), &fields); err != nil || len(fields) != 2 || fields["ready"] != false {
		t.Fatal(fields, err)
	}
	for _, bad := range [][]string{
		{"plan", "[]"}, {"bad", "[]", "--user", f.user},
		{"plan", "[]", "--user"}, {"plan", "[]", "--user", "--cli"},
		{"plan", "[]", "--user", f.user, "--extra"},
		{"plan", "[]", "--user", f.user, "extra"},
	} {
		if _, _, err := runFixture(bad, ""); err == nil {
			t.Error("accepted invalid CLI arguments", bad)
		}
	}
	if out, _, err := runFixture([]string{"--help"}, ""); err != nil || !strings.Contains(out, "Usage:") {
		t.Fatal(out, err)
	}
	assertMissing(t, f.log)
}
