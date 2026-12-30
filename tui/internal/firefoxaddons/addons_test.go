package firefoxaddons

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"howett.net/plist"
)

const browser = "153.9.0"
const testID = "test@example.invalid"
const slug = "test-addon"

func fixture(id string) (metadata, manifest) {
	m := metadata{GUID: id, Slug: slug, Type: "extension", Current: release{Version: "1.2", Compatibility: map[string]bounds{"firefox": {Min: "140.0", Max: "*"}}}}
	if id == dutchID {
		m.Type = "dictionary"
	}
	return m, manifest{Version: "1.2", Browser: &settings{Gecko: gecko{ID: id, Min: "140.0"}}}
}
func xpi(t *testing.T, m *metadata, man manifest, signed bool, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	write := func(name, value string) {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(f, value); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(man)
	if err != nil {
		t.Fatal(err)
	}
	write("manifest.json", string(raw))
	if signed {
		write("META-INF/mozilla.rsa", "test signature metadata")
	}
	for k, v := range files {
		write(k, v)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	m.Current.File.Hash = digest(b.Bytes())
	return b.Bytes()
}
func expectError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want %q, got %v", want, err)
	}
}
func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		edit       func(*metadata, *manifest, *bool)
		after      func(*metadata)
	}{
		{name: "valid"},
		{name: "wrong hash", want: "hash", after: func(m *metadata) { m.Current.File.Hash = "sha256:bad" }},
		{name: "wrong AMO identity", want: "identity", edit: func(m *metadata, _ *manifest, _ *bool) { m.GUID = "bad" }},
		{name: "wrong slug", want: "identity", edit: func(m *metadata, _ *manifest, _ *bool) { m.Slug = "bad" }},
		{name: "wrong type", want: "type", edit: func(m *metadata, _ *manifest, _ *bool) { m.Type = "dictionary" }},
		{name: "wrong manifest id", want: "manifest add-on ID", edit: func(_ *metadata, m *manifest, _ *bool) { m.Browser.Gecko.ID = "bad" }},
		{name: "incompatible AMO", want: "incompatible", edit: func(m *metadata, _ *manifest, _ *bool) { m.Current.Compatibility["firefox"] = bounds{Min: "154.0"} }},
		{name: "incompatible manifest", want: "manifest excludes", edit: func(_ *metadata, m *manifest, _ *bool) { m.Browser.Gecko.Max = "152.*" }},
		{name: "unsigned", want: "signing metadata", edit: func(_ *metadata, _ *manifest, s *bool) { *s = false }},
		{name: "wrong version", want: "manifest release", edit: func(_ *metadata, m *manifest, _ *bool) { m.Version = "2.0" }},
		{name: "legacy applications", edit: func(_ *metadata, m *manifest, _ *bool) { m.Applications = m.Browser; m.Browser = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, man := fixture(testID)
			signed := true
			if tc.edit != nil {
				tc.edit(&m, &man, &signed)
			}
			data := xpi(t, &m, man, signed, nil)
			if tc.after != nil {
				tc.after(&m)
			}
			version, err := validate(browser, testID, slug, m, data)
			if tc.want != "" {
				expectError(t, err, tc.want)
			} else if err != nil || version != "1.2" {
				t.Fatalf("version=%q error=%v", version, err)
			}
		})
	}
}
func TestDictionaryAndLanguagePack(t *testing.T) {
	m, man := fixture(dutchID)
	man.Dictionaries = map[string]string{"nl": "dictionaries/nl.dic"}
	files := map[string]string{"dictionaries/nl.dic": "1\nwoord"}
	data := xpi(t, &m, man, true, files)
	_, err := validate(browser, dutchID, slug, m, data)
	expectError(t, err, "dictionary file")
	files["dictionaries/nl.aff"] = "SET UTF-8"
	data = xpi(t, &m, man, true, files)
	if _, err = validate(browser, dutchID, slug, m, data); err != nil {
		t.Fatal(err)
	}
	m, man = fixture(langpackID)
	man.LangpackID = "nl"
	man.Languages = map[string]json.RawMessage{"nl": json.RawMessage(`{}`)}
	data = xpi(t, &m, man, true, nil)
	sums := fmt.Appendf(nil, "%x  %s\n", sha512.Sum512(data), langpackPath)
	if v, err := validateLanguagePack(browser, sums, data); err != nil || v != "1.2" {
		t.Fatalf("%q %v", v, err)
	}
	for _, s := range [][]byte{nil, append(bytes.Clone(sums), sums...)} {
		_, err := validateLanguagePack(browser, s, data)
		expectError(t, err, "release checksum")
	}
	_, err = validateLanguagePack(browser, []byte(strings.Repeat("0", 128)+"  "+langpackPath), data)
	expectError(t, err, "release hash")
	man.LangpackID = "en"
	data = xpi(t, &m, man, true, nil)
	_, err = validateLanguagePack(browser, fmt.Appendf(nil, "%x  %s", sha512.Sum512(data), langpackPath), data)
	expectError(t, err, "locale")
}
func TestCompatibility(t *testing.T) {
	for _, tc := range []struct {
		min, max string
		want     bool
	}{{"153.0", "153.*", true}, {"154.0", "*", false}, {"1.0", "152.*", false}, {"153.9.0", "153.9.*", true}, {"153.9", "153.9", true}, {"", "", true}} {
		ok, err := compatible(browser, tc.min, tc.max)
		if err != nil || ok != tc.want {
			t.Fatalf("%+v: %v %v", tc, ok, err)
		}
	}
	_, err := compatible(browser, "bad", "")
	expectError(t, err, "unsupported")
}
func TestCheckRaceAndPlist(t *testing.T) {
	esr := browser + "esr"
	base := "https://releases.mozilla.org/pub/firefox/releases/" + esr
	amo := "https://addons.mozilla.org/firefox/downloads/latest/" + slug + "/latest.xpi"
	api := "https://addons.mozilla.org/api/v5/addons/addon/" + slug + "/"
	m, man := fixture(dutchID)
	man.Dictionaries = map[string]string{"nl": "nl.dic"}
	dic := xpi(t, &m, man, true, map[string]string{"nl.dic": "1\nwoord", "nl.aff": "SET UTF-8"})
	md, _ := json.Marshal(m)
	m.Current.File.Hash = digest([]byte("previous release"))
	old, _ := json.Marshal(m)
	lp, lang := fixture(langpackID)
	lang.LangpackID = "nl"
	lang.Languages = map[string]json.RawMessage{"nl": json.RawMessage(`{}`)}
	pack := xpi(t, &lp, lang, true, nil)
	sums := fmt.Appendf(nil, "%x %s", sha512.Sum512(pack), langpackPath)
	policy := map[string]any{"ExtensionSettings": map[string]any{"*": map[string]any{"installation_mode": "blocked"}, dutchID: map[string]any{"install_url": amo, "installation_mode": "normal_installed"}, langpackID: map[string]any{"install_url": base + "/" + langpackPath}}}
	for _, format := range []int{plist.XMLFormat, plist.BinaryFormat} {
		t.Run(fmt.Sprint(format), func(t *testing.T) {
			data, err := plist.Marshal(policy, format)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			fetch := func(u string) ([]byte, error) {
				switch u {
				case api:
					count++
					if count == 1 {
						return old, nil
					}
					return md, nil
				case amo, amo + "?sha256=" + strings.TrimPrefix(digest(dic), "sha256:"):
					return dic, nil
				case base + "/SHA512SUMS":
					return sums, nil
				case base + "/" + langpackPath:
					return pack, nil
				default:
					return nil, fmt.Errorf("unrecognized URL %q", u)
				}
			}
			var output bytes.Buffer
			if err = check(esr, data, &output, fetch); err != nil {
				t.Fatal(err)
			}
			if count != 2 || !strings.Contains(output.String(), "Dutch language pack 1.2 OK") || !strings.Contains(output.String(), slug+" 1.2 OK") {
				t.Fatalf("count=%d output=%s", count, output.String())
			}
		})
	}
}
func TestCheckAMOLatestRetry(t *testing.T) {
	amo := "https://addons.mozilla.org/firefox/downloads/latest/" + slug + "/latest.xpi"
	api := "https://addons.mozilla.org/api/v5/addons/addon/" + slug + "/"
	for _, tc := range []struct {
		name, want                                 string
		retry, stale, invalidHash, invalidManifest bool
	}{
		{name: "fresh download"},
		{name: "cached stale redirect", retry: true},
		{name: "persistent mismatch", retry: true, stale: true, want: "after refreshing metadata and retrying the latest endpoint"},
		{name: "invalid hash on retry", retry: true, invalidHash: true, want: "invalid AMO release hash"},
		{name: "invalid manifest after retry", retry: true, invalidManifest: true, want: "unexpected manifest add-on ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, man := fixture(testID)
			if tc.invalidManifest {
				man.Browser.Gecko.ID = "wrong@example.invalid"
			}
			current := xpi(t, &m, man, true, nil)
			raw, _ := json.Marshal(m)
			keyed := amo + "?sha256=" + strings.TrimPrefix(m.Current.File.Hash, "sha256:")
			oldMeta, oldMan := fixture(testID)
			oldMeta.Current.Version, oldMan.Version = "1.1", "1.1"
			old := xpi(t, &oldMeta, oldMan, true, nil)
			var requests []string
			metadataRequests := 0
			fetch := func(u string) ([]byte, error) {
				requests = append(requests, u)
				switch u {
				case api:
					metadataRequests++
					if metadataRequests == 2 && tc.invalidHash {
						m.Current.File.Hash = "sha256:invalid&untrusted=true"
						return json.Marshal(m)
					}
					return raw, nil
				case amo:
					if tc.retry {
						return old, nil
					}
					return current, nil
				case keyed:
					if tc.stale {
						return old, nil
					}
					return current, nil
				default:
					return nil, fmt.Errorf("unexpected request %q", u)
				}
			}
			version, err := checkAMO(browser, testID, slug, amo, fetch)
			if tc.want != "" {
				expectError(t, err, tc.want)
			} else if err != nil || version != "1.2" {
				t.Fatalf("version=%q error=%v", version, err)
			}
			want := []string{api, amo}
			if tc.retry {
				want = append(want, api)
				if !tc.invalidHash {
					want = append(want, keyed)
				}
			}
			if !slices.Equal(requests, want) {
				t.Fatalf("requests=%v, want %v", requests, want)
			}
		})
	}
}

func TestInvalidWildcard(t *testing.T) {
	for _, wildcard := range []map[string]any{
		{"installation_mode": "force_installed"},
		{"installation_mode": "blocked", "install_url": "https://addons.mozilla.org/test"},
	} {
		policy := map[string]any{"ExtensionSettings": map[string]any{
			"*": wildcard, dutchID: map[string]any{}, langpackID: map[string]any{},
		}}
		data, err := plist.Marshal(policy, plist.XMLFormat)
		if err != nil {
			t.Fatal(err)
		}
		expectError(t, check(browser, data, io.Discard, func(string) ([]byte, error) {
			t.Fatal("wildcard must not be downloaded")
			return nil, nil
		}), "unexpected wildcard")
	}
}

func TestInvalidInput(t *testing.T) {
	m, _ := fixture(testID)
	bad := []byte("not a zip")
	m.Current.File.Hash = digest(bad)
	if _, err := validate(browser, testID, slug, m, bad); err == nil {
		t.Fatal("accepted invalid zip")
	}
	if err := check(browser, []byte("bad plist"), io.Discard, func(string) ([]byte, error) { t.Fatal("unexpected download"); return nil, nil }); err == nil {
		t.Fatal("accepted invalid plist")
	}
	file := filepath.Join(t.TempDir(), "policies.plist")
	if err := os.WriteFile(file, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	expectError(t, Run([]string{browser, file}, nil, io.Discard, io.Discard), "Firefox add-on validation failed")
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDownloadBoundsAndRedirects(t *testing.T) {
	target := "https://addons.mozilla.org/test"
	for _, tc := range []struct {
		name   string
		length int64
		body   string
		status int
		want   string
	}{{"valid", -1, "abc", 200, ""}, {"oversize declared", 4, "abc", 200, "size limit"}, {"oversize streaming", -1, "abcd", 200, "size limit"}, {"not found", 0, "", 404, "404"}} {
		t.Run(tc.name, func(t *testing.T) {
			c := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, ContentLength: tc.length, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
			})}
			got, _, err := downloadOnce(c, target, 3)
			if tc.want != "" {
				expectError(t, err, tc.want)
			} else if err != nil || string(got) != "abc" {
				t.Fatalf("%q %v", got, err)
			}
		})
	}
	for _, tc := range []struct {
		url     string
		allowed bool
	}{{"https://addons.cdn.mozilla.net/x", true}, {"https://archive.mozilla.org/x", true}, {"http://addons.mozilla.org/x", false}, {"https://mozilla.org.evil.test/x", false}, {"https://evil.mozilla.org:8443/x", false}, {"https://user@mozilla.org/x", false}} {
		u, err := url.Parse(tc.url)
		if err != nil {
			t.Fatal(err)
		}
		if (allowRedirect(&http.Request{URL: u}, nil) == nil) != tc.allowed {
			t.Fatalf("incorrect redirect policy for %s", tc.url)
		}
	}
}
