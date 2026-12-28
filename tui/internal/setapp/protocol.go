package setapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

func parseOptions(args []string) (options, error) {
	opts := options{applications: "/Applications", cli: "/opt/homebrew/bin/setapp-cli"}
	positional := []string{}
	flags, hasUser := true, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if flags && arg == "--" {
			flags = false
			continue
		}
		if flags && (arg == "--help" || arg == "-h") {
			opts.help = true
			return opts, nil
		}
		if flags && strings.HasPrefix(arg, "-") && arg != "-" {
			key, value, hasValue := strings.Cut(arg, "=")
			switch key {
			case "--user", "--applications", "--cli":
			default:
				return opts, fmt.Errorf("Unknown Setapp option: %s", key)
			}
			if !hasValue {
				i++
				if i >= len(args) || (strings.HasPrefix(args[i], "-") && args[i] != "-") {
					return opts, fmt.Errorf("%s requires a value", key)
				}
				value = args[i]
			}
			switch key {
			case "--user":
				opts.user, hasUser = value, true
			case "--applications":
				opts.applications = filepath.Clean(value)
			case "--cli":
				opts.cli = filepath.Clean(value)
			}
			continue
		}
		positional = append(positional, arg)
	}
	if len(positional) != 2 || !hasUser || (positional[0] != "plan" && positional[0] != "apply") {
		return opts, errors.New("Expected plan or apply, a JSON app array and --user")
	}
	opts.mode, opts.appsJSON = positional[0], positional[1]
	return opts, nil
}

// encoding/json replaces invalid UTF-8 and unpaired JSON surrogate escapes
// with U+FFFD. App names must not be changed silently before reconciliation.
func validJSON(raw []byte) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	quoted := false
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] == '"':
			quoted = !quoted
		case quoted && raw[i] == '\\':
			// json.Valid already checked escape syntax and bounds.
			i++
			if raw[i] != 'u' {
				continue
			}
			value, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
			i += 4
			switch {
			case value >= 0xD800 && value <= 0xDBFF:
				if i+6 >= len(raw) || string(raw[i+1:i+3]) != "\\u" {
					return false
				}
				low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
				if err != nil || low < 0xDC00 || low > 0xDFFF {
					return false
				}
				i += 6
			case value >= 0xDC00 && value <= 0xDFFF:
				return false
			}
		}
	}
	return true
}

func stringArray(raw []byte) ([]string, error) {
	if !validJSON(raw) {
		return nil, errors.New("Invalid Setapp JSON")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return nil, errors.New("Setapp declaration must be a JSON array")
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		var s string
		if err := json.Unmarshal(item, &s); err != nil || bytes.Equal(bytes.TrimSpace(item), []byte("null")) {
			return nil, fmt.Errorf("Invalid Setapp app name: %s", item)
		}
		result = append(result, s)
	}
	return result, nil
}

func declaration(raw []byte) (map[string]string, error) {
	items, err := stringArray(raw)
	if err != nil {
		return nil, err
	}
	return names(items)
}

// Parse a strict object so unknown, missing or duplicate approval keys cannot
// accidentally become a valid zero-value plan.
func uniqueObject(raw []byte) (map[string]json.RawMessage, error) {
	if !validJSON(raw) {
		return nil, errors.New("Invalid approved Setapp plan")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("Invalid approved Setapp plan")
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("Invalid approved Setapp plan")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("Duplicate approved Setapp plan key: %s", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	return fields, nil
}

func readApproved(in io.Reader) (plan, error) {
	const limit = 4 << 20 // CLI argument and local application inventory are small.
	raw, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return plan{}, err
	}
	if len(raw) > limit {
		return plan{}, errors.New("Approved Setapp plan is too large")
	}
	fields, err := uniqueObject(raw)
	if err != nil {
		return plan{}, err
	}
	stringField := func(name string) (string, error) {
		raw, ok := fields[name]
		var value string
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
			return "", fmt.Errorf("Invalid approved Setapp plan field: %s", name)
		}
		return value, nil
	}
	switch string(bytes.TrimSpace(fields["ready"])) {
	case "false":
		if len(fields) != 2 {
			return plan{}, errors.New("Invalid skipped Setapp plan")
		}
		reason, err := stringField("reason")
		if err != nil {
			return plan{}, err
		}
		return plan{Reason: reason}, nil
	case "true":
	default:
		return plan{}, errors.New("Invalid approved Setapp ready state")
	}
	if len(fields) != 5 {
		return plan{}, errors.New("Invalid approved Setapp plan fields")
	}
	p := plan{Ready: true}
	p.App, err = stringField("app")
	if err != nil || p.App == "" {
		return plan{}, errors.New("Invalid approved Setapp app path")
	}
	for name, target := range map[string]*[]string{
		"installed": &p.Installed, "install": &p.Install, "remove": &p.Remove,
	} {
		*target, err = stringArray(fields[name])
		if err != nil {
			return plan{}, fmt.Errorf("Invalid approved Setapp plan field %s: %w", name, err)
		}
		if _, err := names(*target); err != nil {
			return plan{}, err
		}
	}
	return p, nil
}
