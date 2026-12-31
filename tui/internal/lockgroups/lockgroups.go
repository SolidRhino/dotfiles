// Package lockgroups selects flake update groups and verifies that a candidate
// lockfile leaves every unselected root input's dependency graph unchanged.
package lockgroups

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

var groups = []struct {
	name   string
	inputs []string
}{
	{"foundation", []string{"nixpkgs", "flake-parts", "git-hooks", "home-manager", "nix-darwin", "nixvim"}},
	{"brew", []string{
		"nix-homebrew", "brew-tap-core", "brew-tap-cask", "brew-tap-pvetui",
		"brew-tap-snip", "brew-tap-fuse-t", "brew-tap-rar", "brew-tap-setapp",
		"brew-tap-flux-markdown", "nix4vscode",
	}},
	// Keep both browser sources together so ESR updates remain independent.
	{"firefox", []string{"firefox-darwin", "betterfox"}},
	{"omp", []string{"omp-nix", "mcp-nixos"}},
	{"claude", []string{"claude-code-nix"}},
}

const maxLockBytes = 32 << 20

// A follows reference is deliberately not resolved: the path itself is part
// of the dependency contract. A shared root may change for its followers.
type reference struct {
	id      string
	follows []string // non-nil identifies a follows path, even an empty path
}

type node struct {
	fields map[string]any
	inputs map[string]reference
}

type lock struct {
	root  string
	nodes map[string]*node
}

// readJSON reads exactly one JSON value, rejecting duplicate keys at every
// level. Keep numbers as json.Number, never round large revisions/timestamps
// through binary floating point. The conservative lexical comparison also
// detects any change in a number's representation.
func readJSON(dec *json.Decoder, depth int) (any, error) {
	if depth > 128 {
		return nil, errors.New("JSON nesting exceeds limit")
	}
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		result := make(map[string]any)
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, errors.New("invalid object key")
			}
			if _, duplicate := result[name]; duplicate {
				return nil, fmt.Errorf("duplicate JSON key: %s", name)
			}
			result[name], err = readJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
		}
		if end, err := dec.Token(); err != nil || end != json.Delim('}') {
			return nil, errors.New("invalid JSON object")
		}
		return result, nil
	case json.Delim('['):
		result := []any{}
		for dec.More() {
			item, err := readJSON(dec, depth+1)
			if err != nil {
				return nil, err
			}
			result = append(result, item)
		}
		if end, err := dec.Token(); err != nil || end != json.Delim(']') {
			return nil, errors.New("invalid JSON array")
		}
		return result, nil
	case json.Delim('}'), json.Delim(']'):
		return nil, errors.New("unexpected JSON delimiter")
	default:
		return token, nil
	}
}

func parseReference(value any) (reference, error) {
	switch v := value.(type) {
	case string:
		if v != "" {
			return reference{id: v}, nil
		}
	case []any:
		path := make([]string, len(v))
		for i, part := range v {
			name, ok := part.(string)
			if !ok || name == "" {
				return reference{}, errors.New("invalid follows path")
			}
			path[i] = name
		}
		return reference{follows: path}, nil
	}
	return reference{}, errors.New("invalid lock input reference")
}

// Go's JSON decoder replaces unpaired escaped UTF-16 surrogates with U+FFFD.
// Reject those before decoding, rather than letting malformed data compare
// equal to a genuinely different node value.
func validUnicodeEscapes(data []byte) bool {
	inString := false
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '"':
			inString = !inString
		case '\\':
			if !inString || i+1 >= len(data) {
				continue
			}
			i++
			if data[i] != 'u' {
				continue
			}
			if i+4 >= len(data) {
				return false
			}
			value, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
			if err != nil {
				return false
			}
			i += 4
			if value >= 0xD800 && value <= 0xDBFF {
				if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
					return false
				}
				low, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
				if err != nil || low < 0xDC00 || low > 0xDFFF {
					return false
				}
				i += 6
			} else if value >= 0xDC00 && value <= 0xDFFF {
				return false
			}
		}
	}
	return true
}

func parseLock(data []byte) (*lock, error) {
	if !utf8.Valid(data) || !validUnicodeEscapes(data) {
		return nil, errors.New("invalid Unicode lockfile")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	value, err := readJSON(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected trailing JSON data")
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("lockfile must be an object")
	}
	root, ok := object["root"].(string)
	if !ok || root == "" {
		return nil, errors.New("lockfile is missing its root node")
	}
	nodes, ok := object["nodes"].(map[string]any)
	if !ok {
		return nil, errors.New("lockfile nodes must be an object")
	}
	result := &lock{root: root, nodes: make(map[string]*node, len(nodes))}
	for id, value := range nodes {
		fields, ok := value.(map[string]any)
		if !ok || id == "" {
			return nil, errors.New("invalid lock node")
		}
		for _, name := range []string{"locked", "original"} {
			if raw, exists := fields[name]; exists {
				if _, ok := raw.(map[string]any); !ok {
					return nil, fmt.Errorf("invalid lock node %s metadata: %s", id, name)
				}
			}
		}
		if raw, exists := fields["flake"]; exists {
			if _, ok := raw.(bool); !ok {
				return nil, fmt.Errorf("invalid lock node %s flake flag", id)
			}
		}
		n := &node{fields: fields, inputs: make(map[string]reference)}
		if raw, exists := fields["inputs"]; exists {
			inputs, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid lock inputs for node %s", id)
			}
			for name, child := range inputs {
				ref, err := parseReference(child)
				if err != nil || name == "" {
					return nil, fmt.Errorf("invalid lock input reference on node %s", id)
				}
				n.inputs[name] = ref
			}
			delete(fields, "inputs")
		} else if id == root {
			return nil, errors.New("lockfile root inputs must be an object")
		}
		result.nodes[id] = n
	}
	if result.nodes[root] == nil {
		return nil, errors.New("lockfile root node is missing")
	}
	if err := result.validateGraph(); err != nil {
		return nil, err
	}
	return result, nil
}

// Validate even the selected groups and otherwise unreachable nodes. Detect
// direct-reference cycles and missing nodes without following follows paths.
func (l *lock) validateGraph() error {
	const (
		visiting = 1
		done     = 2
	)
	seen := make(map[string]int, len(l.nodes))
	var visit func(string, int) error
	visit = func(id string, depth int) error {
		if depth > 4096 {
			return errors.New("lock graph nesting exceeds limit")
		}
		switch seen[id] {
		case visiting:
			return fmt.Errorf("Cyclic lock input: %s", id)
		case done:
			return nil
		}
		n := l.nodes[id]
		if n == nil {
			return fmt.Errorf("Missing lock input: %s", id)
		}
		seen[id] = visiting
		for _, ref := range n.inputs {
			if ref.follows == nil {
				if err := visit(ref.id, depth+1); err != nil {
					return err
				}
			}
		}
		seen[id] = done
		return nil
	}
	for id := range l.nodes {
		if err := visit(id, 0); err != nil {
			return err
		}
	}
	return nil
}

func readLock(path string) (*lock, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular lockfile")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLockBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxLockBytes {
		return nil, errors.New("lockfile exceeds size limit")
	}
	return parseLock(data)
}

func selected(group string, l *lock) ([]string, error) {
	actual := l.nodes[l.root].inputs
	known := make(map[string]bool)
	var all, choice []string
	for _, g := range groups {
		for _, name := range g.inputs {
			if known[name] {
				return nil, errors.New("An input belongs to multiple update groups")
			}
			known[name] = true
			all = append(all, name)
		}
		if g.name == group {
			choice = g.inputs
		}
	}
	var missing, unknown []string
	for name := range actual {
		if !known[name] {
			missing = append(missing, name)
		}
	}
	for name := range known {
		if _, exists := actual[name]; !exists {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(unknown)
	if len(missing)+len(unknown) != 0 {
		return nil, fmt.Errorf("Update groups must cover every root input exactly once; missing=%v; unknown=%v", missing, unknown)
	}
	if group == "all" {
		return all, nil
	}
	if choice == nil {
		return nil, errors.New("unknown update group")
	}
	return choice, nil
}

// Compare actual contents, not node IDs. Memoize pairs of nodes instead of
// expanding the entire DAG into duplicated subtrees.
func verify(group string, before, after *lock) error {
	allowed, err := selected(group, before)
	if err != nil {
		return err
	}
	if _, err := selected(group, after); err != nil {
		return err
	}
	ignore := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		ignore[name] = true
	}

	type pair struct{ a, b string }
	equal := make(map[pair]bool)
	var same func(reference, reference) bool
	same = func(a, b reference) bool {
		if a.follows != nil || b.follows != nil {
			return reflect.DeepEqual(a.follows, b.follows)
		}
		p := pair{a.id, b.id}
		if equal[p] {
			return true
		}
		x, y := before.nodes[a.id], after.nodes[b.id]
		if x == nil || y == nil || !reflect.DeepEqual(x.fields, y.fields) || len(x.inputs) != len(y.inputs) {
			return false
		}
		for name, ref := range x.inputs {
			next, ok := y.inputs[name]
			if !ok || !same(ref, next) {
				return false
			}
		}
		equal[p] = true
		return true
	}

	old, new := before.nodes[before.root].inputs, after.nodes[after.root].inputs
	names := make([]string, 0, len(old))
	for name := range old {
		if !ignore[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if !same(old[name], new[name]) {
			return fmt.Errorf("Unselected input changed: %s", name)
		}
	}
	return nil
}

// Run implements inputs GROUP BEFORE and verify GROUP BEFORE AFTER.
// Normal output is only the selected names, one per line; errors go to the
// caller so the single-binary dispatcher can report them exactly once.
func Run(args []string, in io.Reader, out, stderr io.Writer) error {
	if err := run(args, out); err != nil {
		return fmt.Errorf("Flake update group: %w", err)
	}
	return nil
}

func run(args []string, out io.Writer) error {
	if len(args) < 3 || (args[0] != "inputs" && args[0] != "verify") {
		return errors.New("usage: inputs GROUP BEFORE | verify GROUP BEFORE AFTER")
	}
	if (args[0] == "inputs" && len(args) != 3) || (args[0] == "verify" && len(args) != 4) {
		return errors.New("usage: inputs GROUP BEFORE | verify GROUP BEFORE AFTER")
	}
	before, err := readLock(args[2])
	if err != nil {
		return err
	}
	if args[0] == "inputs" {
		names, err := selected(args[1], before)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, strings.Join(names, "\n"))
		return err
	}
	after, err := readLock(args[3])
	if err != nil {
		return err
	}
	return verify(args[1], before, after)
}
