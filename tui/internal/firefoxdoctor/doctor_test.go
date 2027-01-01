package firefoxdoctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"howett.net/plist"
)

const private = "PRIVATE-DO-NOT-PRINT"

type fixture struct {
	t                           *testing.T
	home, root, profile, policy string
	expected                    map[string]any
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, home: t.TempDir()}
	f.root = filepath.Join(f.home, "Library", "Application Support", "Firefox")
	f.profile = filepath.Join(f.root, "Profiles", "default")
	f.policy = filepath.Join(f.home, "policy.plist")
	if err := os.MkdirAll(f.profile, 0700); err != nil {
		t.Fatal(err)
	}
	f.expected = map[string]any{
		"EnterprisePoliciesEnabled": true, "RequestedLocales": []string{"nl", "en-US"},
		"Preferences": map[string]any{
			"spellchecker.dictionary":  map[string]any{"Value": "nl,en-US"},
			"layout.spellcheckDefault": map[string]any{"Value": 1},
		},
		"ExtensionSettings": map[string]any{},
	}
	for _, id := range []string{"langpack-nl@firefox.mozilla.org", "nl-NL@dictionaries.addons.mozilla.org", "uBlock0@raymondhill.net", "sponsorBlocker@ajay.app"} {
		f.expected["ExtensionSettings"].(map[string]any)[id] = map[string]any{"installation_mode": "normal_installed"}
	}
	f.writePolicy(plist.XMLFormat)
	f.write(filepath.Join(f.root, "profiles.ini"), "[Profile0]\nIsRelative=1\nPath=Profiles/default\nDefault=1\n")
	f.write(filepath.Join(f.profile, "prefs.js"),
		"user_pref(\"spellchecker.dictionary\", \"nl,en-US\");\n"+
			"user_pref(\"layout.spellcheckDefault\", 0);\n"+
			fmt.Sprintf("user_pref(\"private.example\", %q);\n", private))
	f.write(filepath.Join(f.profile, "extensions.json"), fmt.Sprintf(`{"addons":[
		{"id":"langpack-nl@firefox.mozilla.org","active":true,"sourceURI":%q},
		{"id":"uBlock0@raymondhill.net","active":false,"userDisabled":true},
		{"id":"sponsorBlocker@ajay.app","active":false},
		{"id":%q,"active":true}]}`, private, private))
	return f
}
func (f *fixture) write(path, data string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) writePolicy(format int) {
	f.t.Helper()
	data := map[string]any{"unrelated": private}
	for k, v := range f.expected {
		data[k] = v
	}
	raw, err := plist.Marshal(data, format)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(f.policy, string(raw))
}
func (f *fixture) run() string {
	f.t.Helper()
	raw, err := json.Marshal(f.expected)
	if err != nil {
		f.t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	err = Run([]string{"--home", f.home, "--policy-plist", f.policy}, bytes.NewReader(raw), &out, &stderr)
	if err != nil {
		f.t.Fatal(err)
	}
	if stderr.Len() != 0 {
		f.t.Fatal("unexpected stderr")
	}
	result := out.String()
	for _, text := range []string{private, f.home, "second-private-id"} {
		if strings.Contains(result, text) {
			f.t.Fatal("private content in output")
		}
	}
	return result
}
func mustContain(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
}
func mustNotContain(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if strings.Contains(out, want) {
			t.Fatalf("unexpected %q in %s", want, out)
		}
	}
}
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			result[path] = string(raw)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSavedStatusesAndPolicy(t *testing.T) {
	for _, format := range []int{plist.XMLFormat, plist.BinaryFormat} {
		t.Run(fmt.Sprint(format), func(t *testing.T) {
			f := newFixture(t)
			f.writePolicy(format)
			before := snapshot(t, f.home)
			out := f.run()
			mustContain(t, out,
				"OK    Firefox declared policy groups match macOS preferences (not runtime status)",
				"OK    Firefox managed default profile selected",
				"OK    Firefox dictionary selection matches",
				"WARN  Firefox spellcheck setting differs",
				"WARN  Firefox requested locales not recorded",
				"OK    Firefox Dutch language pack recorded active",
				"WARN  Firefox Dutch dictionary not recorded",
				"WARN  Firefox uBlock Origin recorded disabled",
				"WARN  Firefox SponsorBlock recorded installed but not active",
				"INFO  Firefox live policy/add-on state not checked; see about:policies and about:addons")
			if !reflect.DeepEqual(before, snapshot(t, f.home)) {
				t.Fatal("diagnostics modified files")
			}
		})
	}
}
func TestMissingDefaultSpellcheckIsInformational(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.profile, "prefs.js"), "user_pref(\"spellchecker.dictionary\", \"nl,en-US\");\n")
	out := f.run()
	mustContain(t, out, "INFO  Firefox spellcheck setting not recorded in prefs.js; requested value matches Firefox default")
	mustNotContain(t, out, "WARN  Firefox spellcheck setting")
}
func TestMissingNondefaultSpellcheckIsWarning(t *testing.T) {
	f := newFixture(t)
	f.expected["Preferences"].(map[string]any)["layout.spellcheckDefault"] = map[string]any{"Value": 2}
	f.writePolicy(plist.XMLFormat)
	f.write(filepath.Join(f.profile, "prefs.js"), "user_pref(\"spellchecker.dictionary\", \"nl,en-US\");\n")
	mustContain(t, f.run(), "WARN  Firefox spellcheck setting not recorded in prefs.js")
}
func TestUnavailablePolicyAndMismatchedProfile(t *testing.T) {
	f := newFixture(t)
	f.write(f.policy, "broken")
	f.write(filepath.Join(f.root, "profiles.ini"), fmt.Sprintf("[Profile0]\nIsRelative=1\nPath=%s\nDefault=1\n", private))
	out := f.run()
	mustContain(t, out, "policy preferences unavailable", "no profile data inspected")
	mustNotContain(t, out, "uBlock Origin")
}
func TestDifferingPolicyAndMissingCache(t *testing.T) {
	f := newFixture(t)
	raw, err := plist.Marshal(map[string]any{"EnterprisePoliciesEnabled": false}, plist.XMLFormat)
	if err != nil {
		t.Fatal(err)
	}
	f.write(f.policy, string(raw))
	if err := os.Remove(filepath.Join(f.profile, "extensions.json")); err != nil {
		t.Fatal(err)
	}
	mustContain(t, f.run(), "4 declared policy groups differ", "add-on inventory unavailable")
}
func TestSymlinkAndNonRegularMetadata(t *testing.T) {
	f := newFixture(t)
	external := filepath.Join(f.home, "external")
	f.write(external, private)
	prefs := filepath.Join(f.profile, "prefs.js")
	if err := os.Remove(prefs); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, prefs); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(f.profile, "extensions.json")
	if err := os.Remove(cache); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(cache, 0600); err != nil {
		t.Fatal(err)
	}
	mustContain(t, f.run(), "stored language/spelling preferences unavailable", "add-on inventory unavailable")
}
func TestOversizedMetadata(t *testing.T) {
	f := newFixture(t)
	for name, size := range map[string]int64{"prefs.js": prefsLimit, "extensions.json": addonsLimit} {
		if err := os.Truncate(filepath.Join(f.profile, name), size+1); err != nil {
			t.Fatal(err)
		}
	}
	mustContain(t, f.run(), "stored language/spelling preferences unavailable", "add-on inventory unavailable")
}
func TestProfileSymlinkEscape(t *testing.T) {
	for _, which := range []string{"Library", "Library/Application Support", "Library/Application Support/Firefox", "Library/Application Support/Firefox/Profiles", "Library/Application Support/Firefox/Profiles/default"} {
		t.Run(which, func(t *testing.T) {
			f := newFixture(t)
			path := filepath.Join(f.home, which)
			external := filepath.Join(f.home, "external-dir")
			if err := os.Rename(path, external); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(external, path); err != nil {
				t.Fatal(err)
			}
			out := f.run()
			mustContain(t, out, "no profile data inspected")
			mustNotContain(t, out, "uBlock Origin")
		})
	}
}
func TestUnknownDeclaredAddonsAggregate(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{private, "second-private-id"} {
		f.expected["ExtensionSettings"].(map[string]any)[id] = map[string]any{"installation_mode": "normal_installed"}
	}
	mustContain(t, f.run(), "2 other declared add-ons: 1 active, 0 disabled, 0 inactive, 1 missing")
}
func TestMalformedCache(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.profile, "extensions.json"), "{")
	mustContain(t, f.run(), "add-on inventory unavailable")
}
func TestRegistryRejectsAmbiguousOrMalformed(t *testing.T) {
	for _, body := range []string{
		"[Profile0]\nDefault=1\nIsRelative=1\nPath=Profiles/default\n[Profile1]\nDefault=1\nIsRelative=1\nPath=Profiles/default",
		"[Profile0]\nDefault=1\nIsRelative=1\nPath=Profiles/default\nPath=Profiles/default",
		"[Profile0]\nDefault=1\nIsRelative=0\nPath=Profiles/default",
		"[Profile0]\nDefault=1\nIsRelative=1\nPath=Profiles/default/../default",
		"[Profile0]\nName=other\n  Default=1\n  IsRelative=1\n  Path=Profiles/default",
	} {
		f := newFixture(t)
		f.write(filepath.Join(f.root, "profiles.ini"), body)
		mustContain(t, f.run(), "no profile data inspected")
	}
}
func TestRegistryStoreSymlinkBoundary(t *testing.T) {
	f := newFixture(t)
	rootPath, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := openAbsoluteDir(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	store := filepath.Join(f.home, "store")
	store, err = filepath.Abs(store)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(store, 0700); err != nil {
		t.Fatal(err)
	}
	store, err = filepath.EvalSymlinks(store)
	if err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(f.root, "profiles.ini")
	data, err := os.ReadFile(registry)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(store, "fixture.ini")
	f.write(target, string(data))
	if err = os.Remove(registry); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, registry); err != nil {
		t.Fatal(err)
	}
	got, err := dir.readRegistry(rootPath, store)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("approved immutable store fixture not read")
	}
	mustContain(t, f.run(), "no profile data inspected") // fixture store is not /nix/store
	outside := filepath.Join(store+"-lookalike", "fixture.ini")
	if err = os.MkdirAll(filepath.Dir(outside), 0700); err != nil {
		t.Fatal(err)
	}
	f.write(outside, string(data))
	if err = os.Remove(registry); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, registry); err != nil {
		t.Fatal(err)
	}
	if _, err = dir.readRegistry(rootPath, store); err == nil {
		t.Fatal("lookalike store escaped boundary")
	}
	// Symlink under approved store but resolving outside it also rejected.
	link := filepath.Join(store, "redirect.ini")
	if err = os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(registry); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(link, registry); err != nil {
		t.Fatal(err)
	}
	if _, err = dir.readRegistry(rootPath, store); err == nil {
		t.Fatal("transitive store symlink escaped boundary")
	}
}
func TestDuplicateAddonEntriesAndStrictFlags(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.profile, "extensions.json"), `{"addons":[
		{"id":"uBlock0@raymondhill.net","active":true,"appDisabled":true},
		{"id":"uBlock0@raymondhill.net","active":true},
		{"id":"sponsorBlocker@ajay.app","active":1},
		{"id":"langpack-nl@firefox.mozilla.org","active":true,"softDisabled":true},
		{"id":"nl-NL@dictionaries.addons.mozilla.org","userDisabled":true}]}`)
	mustContain(t, f.run(), "OK    Firefox uBlock Origin recorded active", "WARN  Firefox SponsorBlock recorded installed but not active", "WARN  Firefox Dutch language pack recorded disabled", "WARN  Firefox Dutch dictionary recorded disabled")
}
func TestInvalidExpectedPolicyDoesNotInspect(t *testing.T) {
	for _, body := range []string{"null", "[]", "false", "{", "{} {}", string([]byte{'"', 0xff, '"'})} {
		var out, stderr bytes.Buffer
		err := Run([]string{"--home", private, "--policy-plist", private}, strings.NewReader(body), &out, &stderr)
		if err == nil {
			t.Fatal("invalid expected policy accepted")
		}
		if out.String() != "WARN  Firefox expected policy unavailable\n" || stderr.Len() != 0 {
			t.Fatal("unexpected output for invalid expected policy")
		}
	}
}
func TestMalformedPrivateInputsAndPolicySymlinks(t *testing.T) {
	f := newFixture(t)
	for _, name := range []string{"prefs.js", "extensions.json"} {
		f.write(filepath.Join(f.profile, name), string([]byte{0xff}))
	}
	out := f.run()
	mustContain(t, out, "stored language/spelling preferences unavailable", "add-on inventory unavailable")
	outside := filepath.Join(f.home, "outside.plist")
	if err := os.Rename(f.policy, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, f.policy); err != nil {
		t.Fatal(err)
	}
	mustContain(t, f.run(), "policy preferences unavailable")
	var buf bytes.Buffer
	if err := Run([]string{"--" + private}, strings.NewReader("{}"), &buf, &buf); err == nil {
		t.Fatal("invalid argument accepted")
	}
	mustNotContain(t, buf.String(), private)
}
func TestBoundedPolicyReadAndNumberTypes(t *testing.T) {
	if _, err := boundedRead(strings.NewReader("123456"), 5); err == nil {
		t.Fatal("oversized read accepted")
	}
	if _, err := boundedRead(strings.NewReader("12345"), 5); err != nil {
		t.Fatal(err)
	}
	if !equalPolicyValue(uint64(9007199254740993), json.Number("9007199254740993")) {
		t.Fatal("lost integer precision")
	}
	if equalPolicyValue(uint64(9007199254740993), json.Number("9007199254740992")) {
		t.Fatal("integer mismatch ignored")
	}
	if equalPolicyValue(true, json.Number("1")) {
		t.Fatal("boolean treated as integer")
	}
	if !equalPolicyValue(float64(0.1), json.Number("0.1")) {
		t.Fatal("identical float mismatch")
	}
	if equalPolicyValue(1, json.Number("1e100000000")) {
		t.Fatal("malformed numeric matched")
	}
	if err := Run([]string{"--help"}, strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyXMLAndBinaryPolicies(t *testing.T) {
	f := newFixture(t)
	for _, raw := range []string{
		"{ EnterprisePoliciesEnabled = YES; }",
		"bplist00" + strings.Repeat("\xff", 32),
		"<?xml version=\"1.0\"?><plist version=\"1.0\"><array/></plist>",
	} {
		f.write(f.policy, raw)
		mustContain(t, f.run(), "WARN  Firefox policy preferences unavailable")
	}
}

func TestRegistryCommentsAndStoredLocales(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.root, "profiles.ini"), "# managed\r\n[Profile0]\r\nisrelative: 1\r\npath = Profiles/default\r\ndefault=1\r\n")
	f.write(filepath.Join(f.profile, "prefs.js"), "user_pref(\"intl.locale.requested\", \"nl,en-US\");\nuser_pref(\"layout.spellcheckDefault\", 1);\n")
	mustContain(t, f.run(), "OK    Firefox managed default profile selected", "OK    Firefox requested locales matches stored preferences", "OK    Firefox spellcheck setting matches stored preferences")
}

func TestWorkflowAddonsNamedSavedStates(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad}", "{d7742d87-e61d-4b78-b8a1-b469842139fa}", "jid1-tfBgelm3d4bLkQ@jetpack"} {
		f.expected["ExtensionSettings"].(map[string]any)[id] = map[string]any{"installation_mode": "normal_installed"}
	}
	f.writePolicy(plist.XMLFormat)
	f.write(filepath.Join(f.profile, "extensions.json"), `{"addons":[
		{"id":"{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad}","active":true},
		{"id":"{d7742d87-e61d-4b78-b8a1-b469842139fa}","active":false,"userDisabled":true}]}`)
	before := snapshot(t, f.home)
	mustContain(t, f.run(),
		"OK    Firefox Refined GitHub recorded active (last saved state)",
		"WARN  Firefox Vimium recorded disabled (last saved state)",
		"WARN  Firefox Copy as Markdown not recorded in profile add-on cache")
	if !reflect.DeepEqual(before, snapshot(t, f.home)) {
		t.Fatal("diagnostics modified files")
	}
}
