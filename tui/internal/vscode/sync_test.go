package vscode

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	appleplist "howett.net/plist"
)

const pin = "/nix/store/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-keep.vsix"

func fixtureManifest() manifest {
	return manifest{EditorVersion: "1.151.1", Extensions: []extension{{ID: "test.keep", Version: "2.0.0", VSIX: pin}}}
}

func mustWanted(t *testing.T) map[string]extension {
	t.Helper()
	wanted, err := desired(fixtureManifest())
	if err != nil {
		t.Fatal(err)
	}
	return wanted
}

func jsonText(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func approval(t *testing.T, wanted map[string]extension, current map[string]string) any {
	t.Helper()
	var approved any
	if err := json.Unmarshal([]byte(jsonText(t, plan(wanted, current))), &approved); err != nil {
		t.Fatal(err)
	}
	return approved
}

func write(t *testing.T, path, body string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), perm); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryAndPlan(t *testing.T) {
	current, err := parseInventory("Test.Keep@1.0.0\r\ntest.extra@1.0.0\r\n")
	if err != nil {
		t.Fatal(err)
	}
	got := plan(mustWanted(t), current)
	expected := `{"installed":{"test.extra":"1.0.0","test.keep":"1.0.0"},"install":[{"id":"test.keep","from":"1.0.0","to":"2.0.0"}],"remove":["test.extra"]}`
	if jsonText(t, got) != expected {
		t.Fatalf("plan mismatch: %s", jsonText(t, got))
	}
	for _, bad := range []string{"not an inventory", "test.keep@1.0.0\nTest.Keep@2.0.0", "test.keep@x", "test.keep@1.0.0@2.0.0", "\n", "test.keep@1.0.0\n\n"} {
		if _, err := parseInventory(bad); err == nil {
			t.Fatalf("accepted malformed inventory %q", bad)
		}
	}
	empty, err := parseInventory("")
	if err != nil || jsonText(t, plan(map[string]extension{}, empty)) != `{"installed":{},"install":[],"remove":[]}` {
		t.Fatalf("empty plan must be arrays/map, not null: %v", err)
	}
}

func TestManifestValidation(t *testing.T) {
	for name, modify := range map[string]func(*manifest){
		"missing version": func(m *manifest) { m.EditorVersion = "" },
		"missing list":    func(m *manifest) { m.Extensions = nil },
		"id":              func(m *manifest) { m.Extensions[0].ID = "--extra" },
		"version":         func(m *manifest) { m.Extensions[0].Version = "latest" },
		"not store":       func(m *manifest) { m.Extensions[0].VSIX = "/tmp/test.vsix" },
		"traversal":       func(m *manifest) { m.Extensions[0].VSIX += "/x.vsix" },
		"same lower-case ID": func(m *manifest) {
			m.Extensions = append(m.Extensions, extension{ID: "TEST.KEEP", Version: "2.0.1", VSIX: pin})
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := fixtureManifest()
			modify(&m)
			if _, err := desired(m); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
}

func currentUser(t *testing.T) string {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("VS Code helper intentionally refuses root")
	}
	raw, err := exec.Command("id", "-un").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func fakeShell(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	return "#!" + path + "\nset -eu\n"
}

const stableProduct = `{"nameShort":"Code","applicationName":"code","quality":"stable","darwinBundleIdentifier":"com.microsoft.VSCode","dataFolderName":".vscode"}`

const plistXML = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Unrelated</key><array><dict><key>CFBundleShortVersionString</key><string>0.0.0</string></dict></array>
<key>CFBundleShortVersionString</key><string>1.150.1</string>
<key>CFBundleExecutable</key><string>Code</string>
</dict></plist>`

func TestDoctorIsReadOnlyAndReportsDrift(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, ".vscode", "extensions")
	write(t, filepath.Join(root, "extensions.json"), `[{"identifier":{"id":"test.keep"},"version":"1.0.0"},{"identifier":{"id":"test.extra"},"version":"1.0.0"}]`, 0600)
	contents := filepath.Join(home, "Visual Studio Code.app", "Contents")
	write(t, filepath.Join(contents, "Resources", "app", "product.json"), stableProduct, 0600)
	binary := filepath.Join(contents, "Resources", "app", "bin", "code")
	log := filepath.Join(home, "unexpected")
	t.Setenv("FIXTURE_LOG", log)
	// The fake CLI writes a marker if invoked. Doctor must never launch it.
	write(t, binary, fakeShell(t)+"printf unexpected > \"$FIXTURE_LOG\"\nexit 91\n", 0700)
	plist := filepath.Join(contents, "Info.plist")
	write(t, plist, plistXML, 0600)
	cli := filepath.Join(home, "brew-code")
	if err := os.Symlink(binary, cli); err != nil {
		t.Fatal(err)
	}
	user := currentUser(t)
	args := []string{"doctor", jsonText(t, fixtureManifest()), "--cli", cli, "--user", user}
	var out bytes.Buffer
	run := func() report {
		t.Helper()
		out.Reset()
		if err := Run(args, strings.NewReader(""), &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		var r report
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("doctor launched VS Code")
		}
		return r
	}
	r := run()
	if r.Editor.Expected != "1.151.1" || r.Editor.Actual == nil || *r.Editor.Actual != "1.150.1" || len(r.Install) != 1 || r.Install[0].From == nil || *r.Install[0].From != "1.0.0" || !reflect.DeepEqual(r.Remove, []string{"test.extra"}) {
		t.Fatalf("unexpected report %s", jsonText(t, r))
	}
	// The same pure Go decoder must read binary property lists on every
	// supported platform, with no external plutil or real profile access.
	encoded, err := appleplist.Marshal(map[string]string{"CFBundleShortVersionString": "1.150.1"}, appleplist.BinaryFormat)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plist, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	r = run()
	if r.Editor.Actual == nil || *r.Editor.Actual != "1.150.1" {
		t.Fatal("binary plist version mismatch")
	}
	t.Setenv("HOME", t.TempDir())
	args[3] = filepath.Join(home, "missing")
	r = run()
	if r.Editor.Actual != nil || len(r.Install) != 1 || r.Install[0].From != nil {
		t.Fatalf("unexpected absent report %s", jsonText(t, r))
	}
}

func TestUnindexedOrMalformedInventory(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "test.extra-1.0.0", "package.json"), "{}", 0600)
	if _, err := localInventory(root); err == nil || !strings.Contains(err.Error(), "without an inventory") {
		t.Fatalf("unexpected error %v", err)
	}
	for _, body := range []string{"null", "{}", `[{"identifier":{"id":"test.keep"}}]`, `[{"identifier":{"id":"TEST.KEEP"},"version":"1.0.0"},{"identifier":{"id":"test.keep"},"version":"2.0.0"}]`} {
		write(t, filepath.Join(root, "extensions.json"), body, 0600)
		if _, err := localInventory(root); err == nil {
			t.Fatalf("accepted malformed index: %s", body)
		}
	}
}

func makeVSIX(t *testing.T, packages ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "extension.vsix")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, p := range packages {
		member, err := w.Create("extension/package.json")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(member, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVerifyArchives(t *testing.T) {
	wanted := mustWanted(t)
	wanted["test.dep"] = extension{ID: "test.dep", Version: "1.0.0", VSIX: pin}
	valid := `{"publisher":"Test","name":"Keep","version":"2.0.0","extensionDependencies":["test.dep"],"extensionPack":["vscode.git"]}`
	for name, tc := range map[string]struct {
		metadata []string
		want     string
	}{
		"valid":                {[]string{valid}, ""},
		"wrong publisher":      {[]string{strings.Replace(valid, `"Test"`, `"Else"`, 1)}, "identity mismatch"},
		"wrong version":        {[]string{strings.Replace(valid, "2.0.0", "2.1.0", 1)}, "identity mismatch"},
		"unlisted dependency":  {[]string{strings.Replace(valid, "test.dep", "test.unknown", 1)}, "requires undeclared"},
		"unlisted pack member": {[]string{strings.Replace(valid, "vscode.git", "test.unknown", 1)}, "requires undeclared"},
		"null dependency list": {[]string{strings.Replace(valid, `["test.dep"]`, "null", 1)}, "invalid VSIX dependencies"},
		"duplicate descriptor": {[]string{valid, valid}, "duplicate VSIX package metadata"},
		"missing descriptor":   {nil, "missing or oversized VSIX"},
	} {
		t.Run(name, func(t *testing.T) {
			e := wanted["test.keep"]
			e.VSIX = makeVSIX(t, tc.metadata...)
			err := verifyArchive("test.keep", e, wanted)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
	e := wanted["test.keep"]
	e.VSIX = filepath.Join(t.TempDir(), "bad.vsix")
	write(t, e.VSIX, "not a zip", 0600)
	if err := verifyArchive("test.keep", e, wanted); err == nil {
		t.Fatal("accepted invalid archive")
	}
}

// Build an inert CLI in the same relative bundle layout as the installed app.
func fixtureCLI(t *testing.T, root, version, body string) (cli, plist string) {
	t.Helper()
	contents := filepath.Join(root, "Visual Studio Code.app", "Contents")
	write(t, filepath.Join(contents, "Resources", "app", "product.json"), stableProduct, 0600)
	cli = filepath.Join(contents, "Resources", "app", "bin", "code")
	plist = filepath.Join(contents, "Info.plist")
	write(t, cli, body, 0700)
	write(t, plist, strings.Replace(plistXML, "1.150.1", version, 1), 0600)
	return cli, plist
}

func TestApplyInstallBeforeRemoveAndFailClosed(t *testing.T) {
	wanted := mustWanted(t)
	before := map[string]string{"test.keep": "1.0.0", "test.extra": "1.0.0"}
	after := map[string]string{"test.keep": "2.0.0", "test.extra": "1.0.0"}
	final := map[string]string{"test.keep": "2.0.0"}
	wantInstall := []string{"--force", "--do-not-include-pack-dependencies", "--install-extension", pin}
	wantRemove := []string{"--uninstall-extension", "test.extra"}
	approved := approval(t, wanted, before)
	for name, tc := range map[string]struct {
		inventories               []map[string]string
		verifyError, installError error
		wantError                 string
		wantCommands              [][]string
	}{
		"success":                    {[]map[string]string{before, after, final, final}, nil, nil, "", [][]string{wantInstall, wantRemove}},
		"inventory changed":          {[]map[string]string{final}, nil, nil, "changed after preview", nil},
		"invalid archive":            {[]map[string]string{before}, errors.New("bad archive"), nil, "bad archive", nil},
		"install invocation failed":  {[]map[string]string{before}, nil, errors.New("install failed"), "install failed", [][]string{wantInstall}},
		"install failed silently":    {[]map[string]string{before, before}, nil, nil, "did not install every pinned version", [][]string{wantInstall}},
		"unapproved extra installed": {[]map[string]string{before, {"test.keep": "2.0.0", "test.extra": "1.0.0", "test.new": "1.0.0"}}, nil, nil, "drifted during installation", [][]string{wantInstall}},
		"removal kills dependency":   {[]map[string]string{before, after, {}}, nil, nil, "affected a declared dependency", [][]string{wantInstall, wantRemove}},
		"new extra after removal":    {[]map[string]string{before, after, {"test.keep": "2.0.0", "test.new": "1.0.0"}}, nil, nil, "Unexpected extensions", [][]string{wantInstall, wantRemove}},
		"remove fails silently":      {[]map[string]string{before, after, after, after}, nil, nil, "does not match", [][]string{wantInstall, wantRemove}},
	} {
		t.Run(name, func(t *testing.T) {
			cli, _ := fixtureCLI(t, t.TempDir(), fixtureManifest().EditorVersion, "")
			var commands [][]string
			var out bytes.Buffer
			var checked bool
			i := 0
			r := runner{cli: cli, out: &out, stderr: io.Discard, list: func() (map[string]string, error) {
				if i >= len(tc.inventories) {
					t.Fatalf("too many list calls")
				}
				v := tc.inventories[i]
				i++
				return v, nil
			}, verify: func(map[string]extension) error { checked = true; return tc.verifyError }, mutate: func(args ...string) error {
				if !checked {
					t.Fatal("mutated before archive verification")
				}
				commands = append(commands, args)
				return tc.installError
			}}
			err := r.apply(wanted, approved, fixtureManifest().EditorVersion)
			if tc.wantError == "" {
				if err != nil || out.String() != "VS Code pinned extensions match.\n" {
					t.Fatalf("unexpected apply result %v %q", err, out.String())
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
			if !reflect.DeepEqual(commands, tc.wantCommands) {
				t.Fatalf("commands=%v, want %v", commands, tc.wantCommands)
			}
		})
	}
}

func TestRunPlanAndApplyInertCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	state := filepath.Join(home, "fixture-inventory")
	log := filepath.Join(home, "fixture-log")
	t.Setenv("FIXTURE_STATE", state)
	t.Setenv("FIXTURE_LOG", log)
	t.Setenv("VSCODE_IPC_HOOK_CLI", "unexpected-remote-editor")
	write(t, state, "test.extra@1.0.0\n", 0600)
	cli, plist := fixtureCLI(t, home, "1.150.1", fakeShell(t)+`[[ -z "${VSCODE_IPC_HOOK_CLI:-}" ]] || exit 99
case "$*" in
"--list-extensions --show-versions")
  printf 'list\n' >> "$FIXTURE_LOG"
  while IFS= read -r line; do printf '%s\n' "$line"; done < "$FIXTURE_STATE"
  ;;
"--uninstall-extension test.extra")
  printf 'remove\n' >> "$FIXTURE_LOG"
  : > "$FIXTURE_STATE"
  ;;
*) exit 42;;
esac
`)
	m := manifest{EditorVersion: "1.151.1", Extensions: []extension{}}
	args := []string{"plan", jsonText(t, m), "--cli", cli, "--user", currentUser(t)}
	var out bytes.Buffer
	if err := Run(args, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	raw := out.String()
	if strings.TrimSpace(raw) != `{"installed":{"test.extra":"1.0.0"},"install":[],"remove":["test.extra"]}` {
		t.Fatal(raw)
	}
	args[0] = "apply"
	out.Reset()
	// Preview may run against an older editor before Homebrew updates it.
	// Apply, however, must refuse every mutation until its exact pin exists.
	if err := Run(args, strings.NewReader(raw), &out, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "1.150.1 does not match pinned version 1.151.1") {
		t.Fatalf("unexpected editor mismatch: %v", err)
	}
	logged, err := os.ReadFile(log)
	if err != nil || string(logged) != "list\n" {
		t.Fatalf("mismatch reached the CLI: %v %q", err, logged)
	}
	write(t, plist, strings.Replace(plistXML, "1.150.1", m.EditorVersion, 1), 0600)

	// An approved plan with an extra field is rejected, even if all the
	// required fields otherwise match.
	extra := strings.TrimSpace(raw)
	extra = extra[:len(extra)-1] + `,"unapproved":true}`
	if err := Run(args, strings.NewReader(extra), &out, io.Discard); err == nil || !strings.Contains(err.Error(), "changed after preview") {
		t.Fatalf("unexpected %v", err)
	}
	b, err := os.ReadFile(log)
	if err != nil || strings.Contains(string(b), "remove") {
		t.Fatalf("mutated on invalid plan: %v %s", err, b)
	}
	if err := Run(args, strings.NewReader(raw), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if out.String() != "VS Code pinned extensions match.\n" {
		t.Fatal(out.String())
	}
	b, err = os.ReadFile(state)
	if err != nil || len(b) != 0 {
		t.Fatalf("inert removal not reflected: %v %s", err, b)
	}
	// Refuse any mismatched configured account before invoking the CLI.
	b, err = os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	before := string(b)
	args[5] = "not-the-current-user"
	if err := Run(args, strings.NewReader(raw), &out, io.Discard); err == nil || !strings.Contains(err.Error(), "configured user") {
		t.Fatalf("unexpected %v", err)
	}
	b, err = os.ReadFile(log)
	if err != nil || string(b) != before {
		t.Fatal("mismatched user reached CLI")
	}
}

func TestApplyRefusesUnverifiableEditor(t *testing.T) {
	wanted := mustWanted(t)
	expected := fixtureManifest().EditorVersion
	for name, modify := range map[string]func(*testing.T, string, string){
		"missing cli": func(t *testing.T, cli, plist string) {
			if err := os.Remove(cli); err != nil {
				t.Fatal(err)
			}
		},
		"missing plist": func(t *testing.T, cli, plist string) {
			if err := os.Remove(plist); err != nil {
				t.Fatal(err)
			}
		},
		"malformed plist": func(t *testing.T, cli, plist string) { write(t, plist, "garbage", 0600) },
		"invalid version": func(t *testing.T, cli, plist string) {
			write(t, plist, strings.Replace(plistXML, "1.150.1", "unknown", 1), 0600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			cli, plist := fixtureCLI(t, t.TempDir(), expected, "")
			modify(t, cli, plist)
			r := runner{cli: cli, out: io.Discard, stderr: io.Discard,
				list: func() (map[string]string, error) { t.Fatal("unverified editor reached inventory CLI"); return nil, nil },
				verify: func(map[string]extension) error {
					t.Fatal("unverified editor reached archive verification")
					return nil
				},
				mutate: func(...string) error { t.Fatal("unverified editor reached mutation"); return nil }}
			if err := r.apply(wanted, nil, expected); err == nil {
				t.Fatal("accepted unverifiable editor")
			}
		})
	}
}

func TestApplyStopsRemovalWhenEditorChangesAfterInstall(t *testing.T) {
	wanted := mustWanted(t)
	expected := fixtureManifest().EditorVersion
	cli, plist := fixtureCLI(t, t.TempDir(), expected, "")
	before := map[string]string{"test.keep": "1.0.0", "test.extra": "1.0.0"}
	after := map[string]string{"test.keep": "2.0.0", "test.extra": "1.0.0"}
	inventory := before
	var commands [][]string
	r := runner{cli: cli, out: io.Discard, stderr: io.Discard,
		list:   func() (map[string]string, error) { return inventory, nil },
		verify: func(map[string]extension) error { return nil },
		mutate: func(args ...string) error {
			commands = append(commands, args)
			inventory = after
			write(t, plist, plistXML, 0600)
			return nil
		},
	}
	err := r.apply(wanted, approval(t, wanted, before), expected)
	if err == nil || !strings.Contains(err.Error(), "does not match pinned version") {
		t.Fatalf("unexpected result: %v", err)
	}
	want := [][]string{{"--force", "--do-not-include-pack-dependencies", "--install-extension", pin}}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("unexpected extension mutation(s) after version drift: %v", commands)
	}
}

func TestCheckNeedsNoCLIOrUser(t *testing.T) {
	m := manifest{EditorVersion: "1.151.1", Extensions: []extension{}}
	out := &bytes.Buffer{}
	if err := Run([]string{"check", jsonText(t, m)}, strings.NewReader(""), out, io.Discard); err != nil || out.Len() != 0 {
		t.Fatalf("check: %v %q", err, out)
	}
	if err := Run([]string{"check", `{"editorVersion":"1.2","extensions":null}`}, strings.NewReader(""), out, io.Discard); err == nil {
		t.Fatal("accepted null extensions")
	}
	if err := Run([]string{"check", fmt.Sprintf("%s {}", jsonText(t, m))}, strings.NewReader(""), out, io.Discard); err == nil {
		t.Fatal("accepted trailing JSON")
	}
}
