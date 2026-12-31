// Package personal validates and normalizes non-secret machine configuration.
// Errors identify the failed check, never the values in the private file.
package personal

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxSize = 16 << 20

var (
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
	keyPattern  = regexp.MustCompile(`^(?:ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(?:256|384|521)) [A-Za-z0-9+/=]+$`)
	idPattern   = regexp.MustCompile(`^[1-9][0-9]*$`)
	errJSON     = errors.New("invalid or ambiguous personal configuration JSON")
)

func invalid(message string) error {
	return errors.New("Personal configuration: " + message)
}

func clean(s string) bool {
	return strings.TrimSpace(s) != "" &&
		strings.IndexFunc(s, func(r rune) bool { return r < 32 || r == 127 }) == -1
}

func cleanString(value any) bool {
	s, ok := value.(string)
	return ok && clean(s)
}

func object(value any) map[string]any {
	m, _ := value.(map[string]any)
	return m
}

func exactFields(m map[string]any, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// encoding/json silently replaces isolated UTF-16 surrogate escapes, which
// would otherwise change a user's data during normalization. Reject them
// before decoding. A string containing a literal backslash is distinguished
// from a JSON escape. JSON syntax itself is checked by the decoder.
func validUnicode(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if i >= len(data) {
			return false
		}
		if data[i] != 'u' {
			continue
		}
		if i+4 >= len(data) {
			return false
		}
		r, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		switch {
		case r >= 0xD800 && r <= 0xDBFF:
			if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
				return false
			}
			lo, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
			if err != nil || lo < 0xDC00 || lo > 0xDFFF {
				return false
			}
			i += 6
		case r >= 0xDC00 && r <= 0xDFFF:
			return false
		}
	}
	return true
}

// Decode with exact number spelling and reject duplicate keys at every level.
// This prevents an ambiguous declaration (including duplicate schema versions)
// from being accepted, and avoids rounding large App Store IDs.
func decode(dec *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, errJSON
	}
	t, err := dec.Token()
	if err != nil {
		return nil, errJSON
	}
	switch t {
	case json.Delim('{'):
		m := make(map[string]any)
		for dec.More() {
			key, err := dec.Token()
			s, ok := key.(string)
			if err != nil || !ok {
				return nil, errJSON
			}
			if _, found := m[s]; found {
				return nil, errJSON
			}
			v, err := decode(dec, depth+1)
			if err != nil {
				return nil, err
			}
			m[s] = v
		}
		if end, err := dec.Token(); err != nil || end != json.Delim('}') {
			return nil, errJSON
		}
		return m, nil
	case json.Delim('['):
		list := make([]any, 0)
		for dec.More() {
			v, err := decode(dec, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		if end, err := dec.Token(); err != nil || end != json.Delim(']') {
			return nil, errJSON
		}
		return list, nil
	case json.Delim('}'), json.Delim(']'):
		return nil, errJSON
	default:
		return t, nil
	}
}

func parse(data []byte) (map[string]any, error) {
	if len(data) > maxSize || !validUnicode(data) {
		return nil, errJSON
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := decode(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errJSON
	}
	m := object(value)
	if m == nil {
		return nil, invalid("expected a JSON object")
	}
	return m, nil
}

// Validate checks an in-memory configuration and returns canonical JSON.
// Rebinding is explicit: only the username and hostname may be replaced.
// Linux allows an explicitly chosen hostname; Darwin must match LocalHostName.
func Validate(data []byte, username, hostname, system string, rebind bool) ([]byte, error) {
	m, err := parse(data)
	if err != nil {
		return nil, err
	}
	if _, present := m["schemaVersion"]; !present {
		m["schemaVersion"] = json.Number("1")
	}
	if m["schemaVersion"] != json.Number("1") {
		return nil, invalid("unsupported schemaVersion (expected integer 1)")
	}
	if rebind {
		m["username"], m["hostname"] = username, hostname
	}
	fields := []string{"schemaVersion", "profile", "username", "hostname", "git", "sshHosts", "homebrew"}
	if firefox, ok := m["firefox"]; ok {
		fields = append(fields, "firefox")
		f := object(firefox)
		if _, ok := f["skipTermsOfUse"].(bool); !exactFields(f, "skipTermsOfUse") || !ok {
			return nil, invalid("Firefox skipTermsOfUse must be an explicit boolean")
		}
	}
	if !exactFields(m, fields...) {
		return nil, invalid("unexpected or missing fields")
	}
	if m["profile"] != "personal" {
		return nil, invalid("set profile to personal; the example is not activatable")
	}
	if username == "" || m["username"] != username || username == "dotfiles-ci" {
		return nil, invalid("username must match the current user")
	}
	host, ok := m["hostname"].(string)
	if !ok || !hostPattern.MatchString(host) || host == "dotfiles-ci" {
		return nil, invalid("invalid real hostname")
	}
	switch system {
	case "Darwin":
		if host != hostname {
			return nil, invalid("hostname must match LocalHostName")
		}
	case "Linux":
	default:
		return nil, invalid("unsupported operating system")
	}
	git := object(m["git"])
	if !exactFields(git, "name", "email", "publicSigningKey") || !cleanString(git["name"]) || !cleanString(git["email"]) {
		return nil, invalid("invalid Git identity")
	}
	key, ok := git["publicSigningKey"].(string)
	if !ok || (key != "" && !keyPattern.MatchString(key)) {
		return nil, invalid("only public SSH signing keys are allowed")
	}
	ssh := object(m["sshHosts"])
	if ssh == nil {
		return nil, invalid("invalid SSH aliases")
	}
	for k, v := range ssh {
		if !clean(k) || k == "*" || !cleanString(v) {
			return nil, invalid("invalid SSH aliases")
		}
	}
	brew := object(m["homebrew"])
	if !exactFields(brew, "casks", "setappApps", "masApps") {
		return nil, invalid("explicit app inventories required")
	}
	for _, field := range []string{"casks", "setappApps"} {
		items, ok := brew[field].([]any)
		if !ok {
			return nil, invalid("invalid or duplicate " + field)
		}
		seen := make(map[string]bool)
		for _, item := range items {
			s, ok := item.(string)
			if !ok || !clean(s) || seen[s] {
				return nil, invalid("invalid or duplicate " + field)
			}
			seen[s] = true
		}
		if system == "Darwin" && field == "casks" && (!seen["visual-studio-code"] || !seen["setapp"]) {
			return nil, invalid("current app reconciliation requires VS Code and Setapp casks")
		}
	}
	mas := object(brew["masApps"])
	if mas == nil {
		return nil, invalid("invalid Mac App Store inventory")
	}
	for k, v := range mas {
		n, ok := v.(json.Number)
		if !clean(k) || !ok || !idPattern.MatchString(string(n)) {
			return nil, invalid("invalid Mac App Store inventory")
		}
	}
	return canonical(m)
}

// Match json.dumps(..., ensure_ascii=False, indent=2, sort_keys=True) + "\n".
// Go already sorts map keys and preserves numbers as json.Number, but its
// encoder always escapes U+2028 and U+2029. Undo only genuine escapes, not
// literal sequences such as the two-character prefix \\u followed by digits.
func canonical(m map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, invalid("could not normalize JSON")
	}
	data := buf.Bytes()
	result := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		if data[i] == '\\' && i+1 < len(data) {
			if i+6 <= len(data) {
				switch string(data[i : i+6]) {
				case `\u2028`:
					result = utf8.AppendRune(result, '\u2028')
					i += 6
					continue
				case `\u2029`:
					result = utf8.AppendRune(result, '\u2029')
					i += 6
					continue
				}
			}
			result = append(result, data[i:i+2]...)
			i += 2
			continue
		}
		result = append(result, data[i])
		i++
	}
	return result, nil
}
