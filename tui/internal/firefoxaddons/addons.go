// Package firefoxaddons verifies declared downloads without starting Firefox or
// modifying any browser profile. Firefox itself authenticates XPI signatures.
package firefoxaddons

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/SolidRhino/dotfiles/tui/internal/plistread"
)

const (
	dutchID      = "nl-NL@dictionaries.addons.mozilla.org"
	langpackID   = "langpack-nl@firefox.mozilla.org"
	langpackPath = "linux-x86_64/xpi/nl.xpi"
	maxBytes     = 64 * 1024 * 1024
)

var (
	amoURL         = regexp.MustCompile(`^https://addons\.mozilla\.org/firefox/downloads/latest/([a-z0-9-]+)/latest\.xpi$`)
	versionPattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)
	sha256Pattern  = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	sha512Pattern  = regexp.MustCompile(`^[a-f0-9]{128}$`)
)

type bounds struct{ Min, Max string }
type release struct {
	Version       string
	File          struct{ Hash string }
	Compatibility map[string]bounds
}
type metadata struct {
	GUID, Slug, Type string
	Current          release `json:"current_version"`
}
type gecko struct {
	ID  string
	Min string `json:"strict_min_version"`
	Max string `json:"strict_max_version"`
}
type settings struct{ Gecko gecko }
type manifest struct {
	Version      string
	Browser      *settings `json:"browser_specific_settings"`
	Applications *settings
	Dictionaries map[string]string
	LangpackID   string `json:"langpack_id"`
	Languages    map[string]json.RawMessage
}

func versionParts(v string) ([]uint64, error) {
	if !versionPattern.MatchString(v) {
		return nil, errors.New("unsupported compatibility version")
	}
	var parts []uint64
	for _, s := range strings.Split(v, ".") {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, errors.New("unsupported compatibility version")
		}
		parts = append(parts, n)
	}
	return parts, nil
}
func padded(v []uint64, n int) []uint64 {
	return append(slices.Clone(v), make([]uint64, max(0, n-len(v)))...)
}
func compatible(browser, minimum, maximum string) (bool, error) {
	current, err := versionParts(browser)
	if err != nil {
		return false, err
	}
	current = padded(current, 4)
	if minimum != "" && minimum != "*" {
		lower, err := versionParts(minimum)
		if err != nil {
			return false, err
		}
		if slices.Compare(current, padded(lower, 4)) < 0 {
			return false, nil
		}
	}
	if maximum != "" && maximum != "*" {
		upper, err := versionParts(strings.TrimSuffix(maximum, ".*"))
		if err != nil {
			return false, err
		}
		if strings.HasSuffix(maximum, ".*") {
			return slices.Compare(current[:min(len(current), len(upper))], upper) <= 0, nil
		}
		return slices.Compare(current, padded(upper, 4)) <= 0, nil
	}
	return true, nil
}
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("input exceeds size limit")
	}
	return b, nil
}
func verifiedManifest(archive *zip.Reader, browser, id string) (manifest, error) {
	var m manifest
	f, err := archive.Open("manifest.json")
	if err != nil {
		return m, err
	}
	defer f.Close()
	raw, err := readBounded(f, maxBytes)
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	s := m.Browser
	if s == nil {
		s = m.Applications
	}
	if s == nil || s.Gecko.ID != id {
		return m, errors.New("unexpected manifest add-on ID")
	}
	ok, err := compatible(browser, s.Gecko.Min, s.Gecko.Max)
	if err != nil {
		return m, err
	}
	if !ok {
		return m, errors.New("manifest excludes locked Firefox")
	}
	for _, entry := range archive.File {
		if strings.HasPrefix(entry.Name, "META-INF/") && strings.HasSuffix(entry.Name, ".rsa") && !entry.FileInfo().IsDir() && entry.UncompressedSize64 > 0 {
			return m, nil
		}
	}
	return m, errors.New("missing AMO signing metadata")
}
func newArchive(data []byte) (*zip.Reader, error) {
	return zip.NewReader(bytes.NewReader(data), int64(len(data)))
}
func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
func validate(browser, id, slug string, m metadata, xpi []byte) (string, error) {
	kind := "extension"
	if id == dutchID {
		kind = "dictionary"
	}
	if m.GUID != id || m.Slug != slug {
		return "", errors.New("unexpected AMO add-on identity")
	}
	if m.Type != kind {
		return "", errors.New("unexpected AMO add-on type")
	}
	if m.Current.File.Hash != digest(xpi) {
		return "", errors.New("download does not match the AMO release hash")
	}
	b, exists := m.Current.Compatibility["firefox"]
	if !exists {
		return "", errors.New("missing Firefox compatibility bounds")
	}
	ok, err := compatible(browser, b.Min, b.Max)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("AMO release is incompatible with locked Firefox")
	}
	archive, err := newArchive(xpi)
	if err != nil {
		return "", err
	}
	man, err := verifiedManifest(archive, browser, id)
	if err != nil {
		return "", err
	}
	if man.Version == "" || man.Version != m.Current.Version {
		return "", errors.New("unexpected manifest release")
	}
	if kind == "dictionary" {
		dic := man.Dictionaries["nl"]
		if !strings.HasSuffix(dic, ".dic") {
			return "", errors.New("unexpected Dutch dictionary file")
		}
		for _, name := range []string{dic, strings.TrimSuffix(dic, ".dic") + ".aff"} {
			if !slices.ContainsFunc(archive.File, func(f *zip.File) bool { return f.Name == name && !f.FileInfo().IsDir() && f.UncompressedSize64 > 0 }) {
				return "", errors.New("missing or empty Dutch dictionary file")
			}
		}
	}
	return man.Version, nil
}
func validateLanguagePack(browser string, checksums, xpi []byte) (string, error) {
	var hashes []string
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[len(fields)-1] == langpackPath {
			hashes = append(hashes, fields[0])
		}
	}
	if len(hashes) != 1 || !sha512Pattern.MatchString(hashes[0]) {
		return "", errors.New("missing or ambiguous Mozilla release checksum")
	}
	if fmt.Sprintf("%x", sha512.Sum512(xpi)) != hashes[0] {
		return "", errors.New("language pack does not match Mozilla release hash")
	}
	archive, err := newArchive(xpi)
	if err != nil {
		return "", err
	}
	man, err := verifiedManifest(archive, browser, langpackID)
	if err != nil {
		return "", err
	}
	if _, ok := man.Languages["nl"]; man.LangpackID != "nl" || !ok {
		return "", errors.New("unexpected language pack locale")
	}
	if man.Version == "" {
		return "", errors.New("missing language pack version")
	}
	return man.Version, nil
}

type fetcher func(string) ([]byte, error)

func check(esr string, data []byte, out io.Writer, fetch fetcher) error {
	browser := strings.TrimSuffix(esr, "esr")
	if _, err := versionParts(browser); err != nil {
		return err
	}
	var policy map[string]any
	if err := plistread.Decode(data, &policy); err != nil {
		return err
	}
	settings, ok := policy["ExtensionSettings"].(map[string]any)
	if !ok {
		return errors.New("missing ExtensionSettings policy")
	}
	if settings[dutchID] == nil || settings[langpackID] == nil {
		return errors.New("Dutch dictionary or language pack is not declared")
	}
	ids := make([]string, 0, len(settings))
	for id := range settings {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p, ok := settings[id].(map[string]any)
		if !ok {
			return fmt.Errorf("%s: invalid policy", id)
		}
		// The wildcard is the default policy, not an installed add-on.
		if id == "*" {
			if p["installation_mode"] != "blocked" || p["install_url"] != nil {
				return errors.New("unexpected wildcard extension policy")
			}
			continue
		}
		url, _ := p["install_url"].(string)
		if id == langpackID {
			release := "https://releases.mozilla.org/pub/firefox/releases/" + esr
			if url != release+"/"+langpackPath {
				return errors.New("unexpected Mozilla language pack URL")
			}
			sums, err := fetch(release + "/SHA512SUMS")
			if err != nil {
				return err
			}
			xpi, err := fetch(url)
			if err != nil {
				return err
			}
			version, err := validateLanguagePack(browser, sums, xpi)
			if err != nil {
				return err
			}
			if _, err = fmt.Fprintf(out, "Dutch language pack %s OK for Firefox %s\n", version, esr); err != nil {
				return err
			}
			continue
		}
		match := amoURL.FindStringSubmatch(url)
		if match == nil {
			return fmt.Errorf("%s: expected official AMO URL", id)
		}
		if mode := p["installation_mode"]; mode != "normal_installed" && mode != "force_installed" {
			return fmt.Errorf("%s: unexpected installation mode", id)
		}
		slug := match[1]
		version, err := checkAMO(browser, id, slug, url, fetch)
		if err != nil {
			return fmt.Errorf("%s: %w", slug, err)
		}
		if _, err = fmt.Fprintf(out, "%s %s OK for Firefox %s\n", slug, version, esr); err != nil {
			return err
		}
	}
	return nil
}
func checkAMO(browser, id, slug, url string, fetch fetcher) (string, error) {
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := fetch("https://addons.mozilla.org/api/v5/addons/addon/" + slug + "/")
		if err != nil {
			return "", err
		}
		var m metadata
		if err = json.Unmarshal(raw, &m); err != nil {
			return "", err
		}
		if !sha256Pattern.MatchString(m.Current.File.Hash) {
			return "", errors.New("invalid AMO release hash")
		}
		target := url
		if attempt == 1 {
			// A publisher may release between requests, or the CDN may retain
			// an older latest.xpi redirect. Refresh the metadata and retry the
			// same official latest endpoint with a release-specific cache key.
			// The validated hash is hex-only, not an arbitrary query value.
			target += "?sha256=" + strings.TrimPrefix(m.Current.File.Hash, "sha256:")
		}
		xpi, err := fetch(target)
		if err != nil {
			return "", err
		}
		if m.Current.File.Hash == digest(xpi) {
			return validate(browser, id, slug, m, xpi)
		}
	}
	return "", errors.New("download does not match the AMO release hash after refreshing metadata and retrying the latest endpoint")
}

// Run checks a Firefox ESR release and its policy plist using official downloads.
func Run(args []string, in io.Reader, out, stderr io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: check-firefox-addons ESR_VERSION POLICY_PLIST")
	}
	f, err := os.Open(args[1])
	if err == nil {
		defer f.Close()
		var data []byte
		data, err = readBounded(f, maxBytes)
		if err == nil {
			err = check(args[0], data, out, download)
		}
	}
	if err != nil {
		return fmt.Errorf("Firefox add-on validation failed: %w", err)
	}
	return nil
}
