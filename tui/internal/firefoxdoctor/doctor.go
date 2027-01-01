// Package firefoxdoctor reads only declared Firefox policy/profile metadata.
// It never launches Firefox and never reports browsing data or private IDs.
package firefoxdoctor

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/SolidRhino/dotfiles/tui/internal/plistread"
	"github.com/SolidRhino/dotfiles/tui/internal/presentation"
)

// Ordered public labels are intentionally the only per-addon output.
var publicAddons = []struct{ id, label string }{
	{"langpack-nl@firefox.mozilla.org", "Dutch language pack"},
	{"nl-NL@dictionaries.addons.mozilla.org", "Dutch dictionary"},
	{"uBlock0@raymondhill.net", "uBlock Origin"},
	{"{d634138d-c276-4fc8-924b-40a0ea21d284}", "1Password"},
	{"ATBC@EasonWong", "Adaptive Tab Bar Color"},
	{"sponsorBlocker@ajay.app", "SponsorBlock"},
	{"gdpr@cavi.au.dk", "Consent-O-Matic"},
	{"deArrow@ajay.app", "DeArrow"},
	{"browser-companion@refine.sh", "Refine"},
	{"{116f2aed-395e-42cd-8bf1-1b221519911d}", "Free Game Claimer"},
	{"{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad}", "Refined GitHub"},
	{"{d7742d87-e61d-4b78-b8a1-b469842139fa}", "Vimium"},
	{"jid1-tfBgelm3d4bLkQ@jetpack", "Copy as Markdown"},
}

const (
	registryLimit = 1024 * 1024
	prefsLimit    = 16 * 1024 * 1024
	addonsLimit   = 32 * 1024 * 1024
	policyLimit   = 32 * 1024 * 1024
)

type reporter struct {
	out io.Writer
	err error
}

func (r *reporter) report(level, message string) {
	if r.err == nil {
		_, r.err = fmt.Fprintf(r.out, "%s Firefox %s\n", presentation.ForWriter(r.out).Status(level), message)
	}
}

// Run implements the Firefox doctor CLI; failed diagnostic checks emit warnings.
// Invalid expected policy input emits a warning and returns a non-nil error.
func Run(args []string, in io.Reader, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("firefox-doctor", flag.ContinueOnError)
	// Flag's default errors include raw input (potentially private).
	flags.SetOutput(io.Discard)
	home := flags.String("home", "", "home directory")
	policyPlist := flags.String("policy-plist", "", "explicit policy fixture; otherwise use macOS defaults")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, "Usage: firefox-doctor --home DIRECTORY [--policy-plist FILE]")
			return nil
		}
		fmt.Fprintln(stderr, "Usage: firefox-doctor --home DIRECTORY [--policy-plist FILE]")
		return errors.New("invalid Firefox doctor arguments")
	}
	if *home == "" || flags.NArg() != 0 {
		return errors.New("Firefox doctor requires --home DIRECTORY")
	}
	r := reporter{out: out}
	data, err := boundedRead(in, policyLimit)
	var expected map[string]any
	if err != nil || decodeJSON(data, &expected) != nil || expected == nil {
		r.report("WARN", "expected policy unavailable")
		return errors.New("Firefox expected policy unavailable")
	}
	r.comparePolicy(expected, *policyPlist)
	profile, err := selectedProfile(*home)
	if err != nil {
		r.report("WARN", "managed default profile not available or not selected in profiles.ini; no profile data inspected")
		return r.err
	}
	defer profile.Close()
	r.report("OK", "managed default profile selected in profiles.ini (not running profile)")
	r.inspectPreferences(profile, expected)
	r.inspectAddons(profile, expected)
	r.report("INFO", "live policy/add-on state not checked; see about:policies and about:addons")
	return r.err
}

func decodeJSON(data []byte, target any) error {
	if !utf8.Valid(data) {
		return errors.New("invalid JSON encoding")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("trailing JSON data")
	}
	return nil
}

func (r *reporter) comparePolicy(expected map[string]any, fixture string) {
	data, err := readPolicy(fixture)
	var actual map[string]any
	if err != nil || plistread.Decode(data, &actual) != nil || actual == nil {
		r.report("WARN", "policy preferences unavailable; use about:policies after launching")
		return
	}
	mismatches := 0
	for key, value := range expected {
		got, ok := actual[key]
		if !ok || !equalPolicyValue(got, value) {
			mismatches++
		}
	}
	if mismatches > 0 {
		r.report("WARN", fmt.Sprintf("%d declared policy groups differ in macOS preferences", mismatches))
	} else {
		r.report("OK", "declared policy groups match macOS preferences (not runtime status)")
	}
}

// Plists use native signed/unsigned integers and floats. JSON uses Number.
// Compare numerical values without rounding a large integer to float64.
func numeric(value any) *big.Rat {
	var r big.Rat
	switch n := value.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return r.SetInt64(i)
		}
		if u, err := strconv.ParseUint(string(n), 10, 64); err == nil {
			return r.SetUint64(u)
		}
		if !strings.ContainsAny(string(n), ".eE") {
			return nil
		}
		f, err := n.Float64()
		if err == nil {
			return r.SetFloat64(f)
		}
	case int:
		return r.SetInt64(int64(n))
	case int64:
		return r.SetInt64(n)
	case uint64:
		return r.SetUint64(n)
	case float64:
		return r.SetFloat64(n)
	}
	return nil
}

func equalPolicyValue(actual, expected any) bool {
	switch value := expected.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok || len(got) != len(value) {
			return false
		}
		for k, item := range value {
			if v, ok := got[k]; !ok || !equalPolicyValue(v, item) {
				return false
			}
		}
		return true
	case []any:
		got, ok := actual.([]any)
		if !ok || len(got) != len(value) {
			return false
		}
		for i, item := range value {
			if !equalPolicyValue(got[i], item) {
				return false
			}
		}
		return true
	case string:
		got, ok := actual.(string)
		return ok && got == value
	case bool:
		got, ok := actual.(bool)
		return ok && got == value
	case nil:
		return actual == nil
	default:
		a, b := numeric(actual), numeric(expected)
		return a != nil && b != nil && a.Cmp(b) == 0
	}
}

var prefPattern = regexp.MustCompile(`^user_pref\(("(?:[^"\\]|\\.)*"),\s*(.*?)\);\s*$`)

func (r *reporter) inspectPreferences(profile *directory, expected map[string]any) {
	preferences, _ := expected["Preferences"].(map[string]any)
	checks := map[string]any{}
	for _, key := range []string{"spellchecker.dictionary", "layout.spellcheckDefault"} {
		if pref, ok := preferences[key].(map[string]any); ok {
			if value, ok := pref["Value"]; ok {
				checks[key] = value
			}
		}
	}
	if locales, ok := expected["RequestedLocales"].([]any); ok {
		values := make([]string, 0, len(locales))
		for _, locale := range locales {
			if name, ok := locale.(string); ok {
				values = append(values, name)
			}
		}
		if len(values) == len(locales) {
			checks["intl.locale.requested"] = strings.Join(values, ",")
		}
	}
	if len(checks) == 0 {
		return
	}
	data, err := profile.readUTF8("prefs.js", prefsLimit)
	if err != nil {
		r.report("WARN", "stored language/spelling preferences unavailable")
		return
	}
	found := map[string]any{}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		match := prefPattern.FindSubmatch(line)
		if match == nil {
			continue
		}
		var key string
		if decodeJSON(match[1], &key) != nil {
			r.report("WARN", "stored language/spelling preferences unavailable")
			return
		}
		if _, ok := checks[key]; ok {
			var value any
			if decodeJSON(match[2], &value) == nil {
				found[key] = value
			}
		}
	}
	for _, pref := range []struct{ key, label string }{
		{"spellchecker.dictionary", "dictionary selection"},
		{"layout.spellcheckDefault", "spellcheck setting"},
		{"intl.locale.requested", "requested locales"},
	} {
		want, ok := checks[pref.key]
		if !ok {
			continue
		}
		got, recorded := found[pref.key]
		if !recorded {
			if pref.key == "layout.spellcheckDefault" && equalPolicyValue(json.Number("1"), want) {
				// Built-in Firefox default: spellcheck multi-line inputs.
				r.report("INFO", "spellcheck setting not recorded in prefs.js; requested value matches Firefox default (not runtime status)")
			} else {
				r.report("WARN", pref.label+" not recorded in prefs.js; policy may still apply")
			}
		} else if equalPolicyValue(got, want) {
			r.report("OK", pref.label+" matches stored preferences")
		} else {
			r.report("WARN", pref.label+" differs in stored preferences")
		}
	}
}

type addonState int

const (
	missing addonState = iota
	inactive
	disabled
	active
)

func (r *reporter) inspectAddons(profile *directory, expected map[string]any) {
	settings, ok := expected["ExtensionSettings"].(map[string]any)
	if !ok {
		return
	}
	// Keep state only for declared IDs, never unknown cache entries.
	inventory := make(map[string]addonState)
	for key := range settings {
		if key != "*" {
			inventory[key] = missing
		}
	}
	if len(inventory) == 0 {
		return
	}
	data, err := profile.readUTF8("extensions.json", addonsLimit)
	var cache map[string]any
	if err != nil || decodeJSON(data, &cache) != nil {
		r.report("WARN", "add-on inventory unavailable; open Firefox and check about:addons")
		return
	}
	addons, ok := cache["addons"].([]any)
	if !ok {
		r.report("WARN", "add-on inventory unavailable; open Firefox and check about:addons")
		return
	}
	for _, item := range addons {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, ok := entry["id"].(string)
		if !ok {
			continue
		}
		state, ok := inventory[id]
		if !ok {
			continue
		}
		isTrue := func(key string) bool {
			flag, _ := entry[key].(bool)
			return flag
		}
		candidate := inactive
		if isTrue("userDisabled") || isTrue("appDisabled") || isTrue("softDisabled") {
			candidate = disabled
		} else if isTrue("active") {
			candidate = active
		}
		if candidate > state {
			inventory[id] = candidate
		}
	}
	for _, addon := range publicAddons {
		state, requested := inventory[addon.id]
		if !requested {
			continue
		}
		switch state {
		case missing:
			r.report("WARN", addon.label+" not recorded in profile add-on cache")
		case active:
			r.report("OK", addon.label+" recorded active (last saved state)")
		case disabled:
			r.report("WARN", addon.label+" recorded disabled (last saved state)")
		default:
			r.report("WARN", addon.label+" recorded installed but not active (last saved state)")
		}
		delete(inventory, addon.id)
	}
	if len(inventory) != 0 {
		counts := [4]int{}
		for _, state := range inventory {
			counts[state]++
		}
		level := "WARN"
		if counts[active] == len(inventory) {
			level = "OK"
		}
		r.report(level, fmt.Sprintf("%d other declared add-ons: %d active, %d disabled, %d inactive, %d missing (last saved state)",
			len(inventory), counts[active], counts[disabled], counts[inactive], counts[missing]))
	}
}
