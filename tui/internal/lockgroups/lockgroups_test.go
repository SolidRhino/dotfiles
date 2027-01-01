package lockgroups

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type object = map[string]any

func fixture() object {
	nodes := object{}
	inputs := object{}
	for _, g := range groups {
		for _, name := range g.inputs {
			inputs[name] = name
			nodes[name] = object{"locked": object{"rev": "old-" + name}}
		}
	}
	nodes["root"] = object{"inputs": inputs}
	nodes["child"] = object{"locked": object{"rev": "old-child"}}
	nodes["omp-nix"].(object)["inputs"] = object{"nixpkgs": []string{"nixpkgs"}, "direct": "child"}
	return object{"root": "root", "nodes": nodes}
}

func raw(t *testing.T, data object) []byte {
	t.Helper()
	v, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func parse(t *testing.T, data object) *lock {
	t.Helper()
	l, err := parseLock(raw(t, data))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func nodes(data object) object {
	return data["nodes"].(object)
}

func pinned(data object, id string) object {
	return nodes(data)[id].(object)["locked"].(object)
}

func inputs(data object, id string) object {
	return nodes(data)[id].(object)["inputs"].(object)
}

func wantErr(t *testing.T, err error, needle string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), needle) {
		t.Fatalf("want error containing %q, got %v", needle, err)
	}
}

func TestSelectionOrderAndCoverage(t *testing.T) {
	l := parse(t, fixture())
	want := map[string][]string{
		"foundation": {"nixpkgs", "flake-parts", "git-hooks", "home-manager", "nix-darwin", "nixvim"},
		"firefox":    {"firefox-darwin", "betterfox"},
		"apps": {"nix-homebrew", "brew-tap-core", "brew-tap-cask", "brew-tap-pvetui",
			"brew-tap-snip", "brew-tap-fuse-t", "brew-tap-rar", "brew-tap-setapp",
			"brew-tap-flux-markdown", "nix4vscode", "omp-nix", "mcp-nixos", "claude-code-nix"},
	}
	var all []string
	for _, group := range []string{"foundation", "firefox", "apps"} {
		all = append(all, want[group]...)
	}
	want["all"] = all
	for name, expected := range want {
		got, err := selected(name, l)
		if err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("%s: selected=%v error=%v want=%v", name, got, err, expected)
		}
	}
	for _, retired := range []string{"unknown", "brew", "omp", "claude"} {
		_, err := selected(retired, l)
		wantErr(t, err, "unknown update group")
	}
}

func TestFutureAndMissingRootRequireExplicitGroup(t *testing.T) {
	before := fixture()
	inputs(before, "root")["new-tool"] = "new-tool"
	nodes(before)["new-tool"] = object{"locked": object{"rev": "old"}}
	_, err := selected("foundation", parse(t, before))
	wantErr(t, err, "missing=[new-tool]")
	delete(inputs(before, "root"), "betterfox")
	_, err = selected("all", parse(t, before))
	wantErr(t, err, "unknown=[betterfox]")
	wantErr(t, verify("all", parse(t, fixture()), parse(t, before)), "cover every root input")
}

func TestSelectedChangeAndFollowers(t *testing.T) {
	before, after := fixture(), fixture()
	pinned(after, "nixpkgs")["rev"] = "new"
	for _, group := range []string{"foundation", "all"} {
		if err := verify(group, parse(t, before), parse(t, after)); err != nil {
			t.Fatalf("%s: %v", group, err)
		}
	}
	wantErr(t, verify("apps", parse(t, before), parse(t, after)), "Unselected input changed: nixpkgs")
}

func TestFlakePartsFoundationOnly(t *testing.T) {
	after := fixture()
	pinned(after, "flake-parts")["rev"] = "new"
	for _, g := range groups {
		err := verify(g.name, parse(t, fixture()), parse(t, after))
		if g.name == "foundation" {
			if err != nil {
				t.Fatal(err)
			}
		} else {
			wantErr(t, err, "Unselected input changed: flake-parts")
		}
	}
}

func TestTransitiveDriftAndNodeRename(t *testing.T) {
	before, after := fixture(), fixture()
	pinned(after, "child")["rev"] = "new-child"
	wantErr(t, verify("firefox", parse(t, before), parse(t, after)), "Unselected input changed: omp-nix")
	if err := verify("apps", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	after = fixture()
	nodes(after)["renamed"] = nodes(after)["child"]
	delete(nodes(after), "child")
	inputs(after, "omp-nix")["direct"] = "renamed"
	if err := verify("firefox", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	// The root and direct node IDs are also insignificant.
	nodes(after)["another-root"] = nodes(after)["root"]
	delete(nodes(after), "root")
	after["root"] = "another-root"
	nodes(after)["new-omp-id"] = nodes(after)["omp-nix"]
	delete(nodes(after), "omp-nix")
	inputs(after, "another-root")["omp-nix"] = "new-omp-id"
	if err := verify("firefox", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
}

func TestCombinedAppsIsolation(t *testing.T) {
	before, after := fixture(), fixture()
	for _, name := range []string{"brew-tap-core", "nix4vscode", "omp-nix", "mcp-nixos", "claude-code-nix"} {
		pinned(after, name)["rev"] = "new"
	}
	if err := verify("apps", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"foundation", "firefox"} {
		wantErr(t, verify(group, parse(t, before), parse(t, after)), "Unselected input changed:")
	}
	for _, name := range []string{"nixpkgs", "betterfox"} {
		drift := fixture()
		pinned(drift, name)["rev"] = "new"
		wantErr(t, verify("apps", parse(t, before), parse(t, drift)), "Unselected input changed: "+name)
	}
}

func TestFirefoxPairIsolation(t *testing.T) {
	after := fixture()
	pinned(after, "firefox-darwin")["rev"] = "new"
	pinned(after, "betterfox")["rev"] = "new"
	if err := verify("firefox", parse(t, fixture()), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"apps", "foundation"} {
		wantErr(t, verify(group, parse(t, fixture()), parse(t, after)), "Unselected input changed: betterfox")
	}
	pinned(after, "brew-tap-core")["rev"] = "new"
	wantErr(t, verify("firefox", parse(t, fixture()), parse(t, after)), "Unselected input changed: brew-tap-core")
}

func TestFollowsIsAPathNotAnExpandedNode(t *testing.T) {
	before, after := fixture(), fixture()
	inputs(after, "omp-nix")["nixpkgs"] = []string{"home-manager"}
	wantErr(t, verify("foundation", parse(t, before), parse(t, after)), "Unselected input changed: omp-nix")
	// The guard doesn't traverse follows paths or mistake them for node IDs.
	inputs(before, "omp-nix")["nixpkgs"] = []string{"non-node-name", "also-not-a-node"}
	inputs(after, "omp-nix")["nixpkgs"] = []string{"non-node-name", "also-not-a-node"}
	if err := verify("foundation", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	inputs(after, "omp-nix")["nixpkgs"] = []string{}
	wantErr(t, verify("firefox", parse(t, before), parse(t, after)), "Unselected input changed: omp-nix")
	inputs(before, "omp-nix")["nixpkgs"] = []string{}
	if err := verify("firefox", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	inputs(after, "omp-nix")["nixpkgs"] = "nixpkgs"
	wantErr(t, verify("firefox", parse(t, before), parse(t, after)), "Unselected input changed: omp-nix")
}

func TestMetadataAndNumberPrecision(t *testing.T) {
	before, after := fixture(), fixture()
	pinned(before, "child")["lastModified"] = json.Number("9007199254740992")
	pinned(after, "child")["lastModified"] = json.Number("9007199254740993")
	wantErr(t, verify("firefox", parse(t, before), parse(t, after)), "Unselected input changed: omp-nix")
	pinned(after, "child")["lastModified"] = json.Number("9007199254740992")
	if err := verify("firefox", parse(t, before), parse(t, after)); err != nil {
		t.Fatal(err)
	}
	nodes(after)["child"].(object)["flake"] = false
	wantErr(t, verify("firefox", parse(t, before), parse(t, after)), "Unselected input changed: omp-nix")
}

func TestInvalidJSONAndGraphFailClosed(t *testing.T) {
	for name, data := range map[string]string{
		"invalid syntax":      "{",
		"multiple documents":  `{}{}`,
		"duplicate top key":   `{"root":"a","root":"b","nodes":{}}`,
		"duplicate nested":    `{"nodes":{"root":{"inputs":{"key":"a","key":"b"}}},"root":"root"}`,
		"escaped duplicate":   `{"root":"a","r\u006fot":"b","nodes":{}}`,
		"invalid unicode":     `{"root":"\ud800","nodes":{}}`,
		"low surrogate alone": `{"root":"\udc00","nodes":{}}`,
		"no root":             `{"nodes":{}}`,
		"missing root":        `{"nodes":{},"root":"root"}`,
		"no root inputs":      `{"nodes":{"root":{}},"root":"root"}`,
		"nonobject nodes":     `{"nodes":[],"root":"root"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseLock([]byte(data)); err == nil {
				t.Fatal("malformed lock was accepted")
			}
		})
	}
	for name, mutate := range map[string]func(object){
		"missing direct reference": func(d object) { delete(nodes(d), "child") },
		"selected cycle": func(d object) {
			nodes(d)["child"].(object)["inputs"] = object{"back": "omp-nix"}
		},
		"unused invalid node": func(d object) {
			nodes(d)["unreachable"] = object{"inputs": object{"missing": "does-not-exist"}}
		},
		"invalid reference type": func(d object) { inputs(d, "omp-nix")["direct"] = 42 },
		"invalid follows":        func(d object) { inputs(d, "omp-nix")["direct"] = []any{"child", 2} },
		"null reference":         func(d object) { inputs(d, "omp-nix")["direct"] = nil },
		"null inputs":            func(d object) { nodes(d)["omp-nix"].(object)["inputs"] = nil },
		"node not object":        func(d object) { nodes(d)["child"] = true },
		"invalid metadata":       func(d object) { nodes(d)["child"].(object)["locked"] = []string{} },
	} {
		t.Run(name, func(t *testing.T) {
			data := fixture()
			mutate(data)
			if _, err := parseLock(raw(t, data)); err == nil {
				t.Fatal("malformed graph was accepted")
			}
		})
	}
	if !validUnicodeEscapes([]byte(`"valid \uD83D\uDC69 and \\uD800"`)) {
		t.Fatal("correct surrogate pair or escaped literal rejected")
	}
}

func TestRunCLI(t *testing.T) {
	dir := t.TempDir()
	before, after := filepath.Join(dir, "before.lock"), filepath.Join(dir, "after.lock")
	if err := os.WriteFile(before, raw(t, fixture()), 0600); err != nil {
		t.Fatal(err)
	}
	candidate := fixture()
	pinned(candidate, "omp-nix")["rev"] = "new"
	if err := os.WriteFile(after, raw(t, candidate), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	run := func(args ...string) error { return Run(args, nil, &out, io.Discard) }
	if err := run("inputs", "firefox", before); err != nil || out.String() != "firefox-darwin\nbetterfox\n" {
		t.Fatalf("inputs output %q, error %v", out.String(), err)
	}
	out.Reset()
	if err := run("verify", "apps", before, after); err != nil || out.Len() != 0 {
		t.Fatalf("verify output %q, error %v", out.String(), err)
	}
	wantErr(t, run("verify", "firefox", before, after), "Flake update group: Unselected input changed: omp-nix")
	if out.Len() != 0 {
		t.Fatal("verify unexpectedly produced stdout")
	}
	for _, args := range [][]string{{}, {"inputs", "apps", before, after}, {"verify", "apps", before}, {"unknown", "apps", before}, {"inputs", "apps", dir}} {
		if err := run(args...); err == nil {
			t.Fatalf("invalid CLI args %v accepted", args)
		}
	}
}
