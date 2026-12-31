package personal

import (
	"bytes"
	"strings"
	"testing"
)

const fixture = `{
  "profile":"personal",
  "username":"fixture-user",
  "hostname":"fixture-host",
  "git":{"name":"Éxample & <demo> 🎈 \u2028 \u2029 \\u2028","email":"fake@example.invalid","publicSigningKey":""},
  "sshHosts":{"z":"host-z","é":"host-e"},
  "firefox":{"skipTermsOfUse":false},
  "homebrew":{"casks":["setapp","visual-studio-code"],"setappApps":[],"masApps":{"Example":123456789012345678901234567890}}
}`

// Exact byte format emitted by the former Python validator. In particular,
// genuine Unicode separators stay UTF-8 while literal escape text stays
// escaped, and arbitrary positive integer IDs are not rounded.
const golden = "{\n" +
	"  \"firefox\": {\n    \"skipTermsOfUse\": false\n  },\n" +
	"  \"git\": {\n    \"email\": \"fake@example.invalid\",\n    \"name\": \"Éxample & <demo> 🎈 \u2028 \u2029 \\\\u2028\",\n    \"publicSigningKey\": \"\"\n  },\n" +
	"  \"homebrew\": {\n    \"casks\": [\n      \"setapp\",\n      \"visual-studio-code\"\n    ],\n    \"masApps\": {\n      \"Example\": 123456789012345678901234567890\n    },\n    \"setappApps\": []\n  },\n" +
	"  \"hostname\": \"fixture-host\",\n" +
	"  \"profile\": \"personal\",\n" +
	"  \"schemaVersion\": 1,\n" +
	"  \"sshHosts\": {\n    \"z\": \"host-z\",\n    \"é\": \"host-e\"\n  },\n" +
	"  \"username\": \"fixture-user\"\n}\n"

func validateFixture(raw string) ([]byte, error) {
	return Validate([]byte(raw), "fixture-user", "fixture-host", "Darwin", false)
}

func replace(raw, old, new string) string {
	if !strings.Contains(raw, old) {
		panic("fixture replacement did not match")
	}
	return strings.Replace(raw, old, new, 1)
}

func TestCanonicalLegacyAndUnicode(t *testing.T) {
	for _, raw := range []string{
		fixture,
		replace(fixture, "\"profile\":", "\"schemaVersion\":1,\"profile\":"),
		golden,
		replace(fixture, "🎈", `\uD83C\uDF88`),
	} {
		got, err := validateFixture(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, []byte(golden)) {
			t.Fatalf("canonical bytes differ:\n%s\nwant:\n%s", got, golden)
		}
	}
}

func TestRejectInvalidSchema(t *testing.T) {
	for _, value := range []string{"0", "-1", "2", "1.0", "1e0", "true", "false", "null", `"1"`, "{}", "[]"} {
		t.Run(value, func(t *testing.T) {
			raw := replace(fixture, "\"profile\":", "\"schemaVersion\":"+value+",\"profile\":")
			if _, err := validateFixture(raw); err == nil || !strings.Contains(err.Error(), "schemaVersion") {
				t.Fatalf("schema validation error: %v", err)
			}
			if _, err := Validate([]byte(raw), "new-user", "new-host", "Darwin", true); err == nil {
				t.Fatal("rebind bypassed invalid schema")
			}
		})
	}
}

func TestSchemaAndTypeChecks(t *testing.T) {
	tests := []struct{ name, old, new, message string }{
		{"extra field", `"profile":`, `"privateKey":"DO-NOT-PRINT","profile":`, "unexpected or missing fields"},
		{"missing field", `"git":{`, `"other":{`, "unexpected or missing fields"},
		{"public fixture", `"personal"`, `"example"`, "example is not activatable"},
		{"profile null", `"personal"`, "null", "example is not activatable"},
		{"username mismatch", `"fixture-user"`, `"DO-NOT-PRINT"`, "username must match"},
		{"username wrong type", `"fixture-user"`, "{}", "username must match"},
		{"host mismatch", `"fixture-host"`, `"DO-NOT-PRINT"`, "hostname must match"},
		{"host invalid", `"fixture-host"`, `"bad.host"`, "invalid real hostname"},
		{"host public fixture", `"fixture-host"`, `"dotfiles-ci"`, "invalid real hostname"},
		{"git invalid", `"email":"fake@example.invalid"`, `"email":true`, "invalid Git identity"},
		{"git blank", `"email":"fake@example.invalid"`, `"email":"  "`, "invalid Git identity"},
		{"private key", `"publicSigningKey":""`, `"publicSigningKey":"-----BEGIN PRIVATE KEY-----DO-NOT-PRINT"`, "only public SSH signing keys"},
		{"key nonstring", `"publicSigningKey":""`, `"publicSigningKey":{}`, "only public SSH signing keys"},
		{"key type", `"publicSigningKey":""`, `"publicSigningKey":"unknown ABC"`, "only public SSH signing keys"},
		{"key trailing newline", `"publicSigningKey":""`, `"publicSigningKey":"ssh-ed25519 ABC\n"`, "only public SSH signing keys"},
		{"ssh wildcard", `"z":"host-z"`, `"*":"host-z"`, "invalid SSH aliases"},
		{"ssh blank", `"z":"host-z"`, `"z":" "`, "invalid SSH aliases"},
		{"ssh wrong type", `"z":"host-z"`, `"z":1`, "invalid SSH aliases"},
		{"ssh control", `"z":"host-z"`, `"z":"bad\u007f"`, "invalid SSH aliases"},
		{"apps missing inventory", `"setappApps":`, `"extra":`, "explicit app inventories"},
		{"cask missing", `"casks":["setapp","visual-studio-code"]`, `"casks":["setapp"]`, "requires VS Code and Setapp"},
		{"cask duplicate", `"casks":["setapp","visual-studio-code"]`, `"casks":["setapp","visual-studio-code","setapp"]`, "invalid or duplicate casks"},
		{"cask nonstring", `"casks":["setapp","visual-studio-code"]`, `"casks":["setapp",1]`, "invalid or duplicate casks"},
		{"cask wrong type", `"casks":["setapp","visual-studio-code"]`, `"casks":{}`, "invalid or duplicate casks"},
		{"Setapp duplicate", `"setappApps":[]`, `"setappApps":["same","same"]`, "invalid or duplicate setappApps"},
		{"Setapp control", `"setappApps":[]`, `"setappApps":["bad\nname"]`, "invalid or duplicate setappApps"},
		{"Setapp blank", `"setappApps":[]`, `"setappApps":[" "]`, "invalid or duplicate setappApps"},
		{"Setapp null", `"setappApps":[]`, `"setappApps":null`, "invalid or duplicate setappApps"},
		{"MAS bool", `123456789012345678901234567890`, "true", "invalid Mac App Store inventory"},
		{"MAS fraction", `123456789012345678901234567890`, "1.0", "invalid Mac App Store inventory"},
		{"MAS exponent", `123456789012345678901234567890`, "1e2", "invalid Mac App Store inventory"},
		{"MAS zero", `123456789012345678901234567890`, "0", "invalid Mac App Store inventory"},
		{"MAS negative", `123456789012345678901234567890`, "-1", "invalid Mac App Store inventory"},
		{"MAS string", `123456789012345678901234567890`, `"1"`, "invalid Mac App Store inventory"},
		{"Firefox wrong type", "false", "1", "must be an explicit boolean"},
		{"Firefox null", "false", "null", "must be an explicit boolean"},
		{"Firefox string", "false", `"false"`, "must be an explicit boolean"},
		{"Firefox extra", `{"skipTermsOfUse":false}`, `{"skipTermsOfUse":false,"extra":false}`, "must be an explicit boolean"},
		{"Firefox missing field", `{"skipTermsOfUse":false}`, "{}", "must be an explicit boolean"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := replace(fixture, tt.old, tt.new)
			got, err := validateFixture(raw)
			if err == nil || !strings.Contains(err.Error(), tt.message) || got != nil || strings.Contains(err.Error(), "DO-NOT-PRINT") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRebindAndLinux(t *testing.T) {
	// Linux deliberately does not require the kernel hostname to match.
	if _, err := Validate([]byte(fixture), "fixture-user", "different-host", "Linux", false); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		fixture,
		replace(replace(fixture, `"username":"fixture-user",`, ""), `"hostname":"fixture-host",`, ""),
	} {
		got, err := Validate([]byte(raw), "new-user", "new-host", "Darwin", true)
		if err != nil {
			t.Fatal(err)
		}
		want := replace(replace(golden, "fixture-user", "new-user"), "fixture-host", "new-host")
		if string(got) != want {
			t.Fatal("rebinding changed fields other than the machine identity")
		}
	}
	if _, err := Validate([]byte(fixture), "new-user", "bad.host", "Linux", true); err == nil {
		t.Fatal("invalid rebound hostname accepted")
	}
	if _, err := Validate([]byte(fixture), "fixture-user", "fixture-host", "unsupported", false); err == nil {
		t.Fatal("unsupported system accepted")
	}
}

func TestLinuxInventoryCanBeEmpty(t *testing.T) {
	raw := replace(fixture, `"casks":["setapp","visual-studio-code"]`, `"casks":[]`)
	raw = replace(raw, `"masApps":{"Example":123456789012345678901234567890}`, `"masApps":{}`)
	normalized, err := Validate([]byte(raw), "fixture-user", "fixture-host", "Linux", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"casks": []`, `"setappApps": []`, `"masApps": {}`} {
		if !bytes.Contains(normalized, []byte(field)) {
			t.Fatalf("explicit empty inventory not preserved: %s", field)
		}
	}
	// Restoring the Linux-only inventory on Darwin must not silently
	// bypass its required applications, even with explicit rebinding.
	if _, err := Validate(normalized, "new-user", "new-host", "Darwin", true); err == nil ||
		!strings.Contains(err.Error(), "requires VS Code and Setapp") {
		t.Fatalf("Linux-only inventory accepted on Darwin: %v", err)
	}
	// A Mac-to-Linux restore preserves the Mac app choices for portability.
	rebound, err := Validate([]byte(fixture), "new-user", "new-host", "Linux", true)
	if err != nil {
		t.Fatal(err)
	}
	want := replace(replace(golden, "fixture-user", "new-user"), "fixture-host", "new-host")
	if string(rebound) != want {
		t.Fatal("Linux restore modified Mac inventory")
	}
	for _, invalid := range []string{
		replace(raw, `"casks":[]`, `"casks":null`),
		replace(raw, `"setappApps":[],`, ""),
		replace(raw, `"masApps":{}`, `"masApps":null`),
		replace(raw, `"casks":[]`, `"casks":["duplicate","duplicate"]`),
	} {
		if _, err := Validate([]byte(invalid), "fixture-user", "fixture-host", "Linux", false); err == nil {
			t.Fatal("invalid Linux inventory accepted")
		}
	}
}

func TestAcceptedOptionalAndPublicKeys(t *testing.T) {
	for _, key := range []string{"ssh-ed25519 AAA=", "ssh-rsa AAA=", "ecdsa-sha2-nistp256 AAA=", "ecdsa-sha2-nistp384 AAA=", "ecdsa-sha2-nistp521 AAA="} {
		raw := replace(fixture, `"publicSigningKey":""`, `"publicSigningKey":"`+key+`"`)
		if _, err := validateFixture(raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{
		replace(fixture, `"firefox":{"skipTermsOfUse":false},`, ""),
		replace(fixture, "false", "true"),
		replace(fixture, `"setappApps":[]`, `"setappApps":["Example"]`),
	} {
		if _, err := validateFixture(raw); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRejectAmbiguousAndMalformedJSON(t *testing.T) {
	for _, raw := range []string{
		"", "[1]", "null", "{", fixture + " true",
		replace(fixture, `"profile":`, `"schemaVersion":1,"schemaVersion":2,"profile":`),
		replace(fixture, `"username":`, `"username":"duplicate","username":`),
		replace(fixture, `"z":"host-z"`, `"z":"host-z","\u007a":"host-z"`),
		replace(fixture, "É", "\xff"),
		replace(fixture, "🎈", `\uD83C`),
		replace(fixture, "🎈", `\uDF88`),
		replace(fixture, "🎈", `\uD83C\u0041`),
		replace(fixture, "🎈", `\uGGGG`),
	} {
		if got, err := validateFixture(raw); got != nil || err == nil {
			t.Fatal("invalid JSON accepted")
		}
		if _, err := Validate([]byte(raw), "new-user", "new-host", "Darwin", true); err == nil {
			t.Fatal("rebinding accepted invalid JSON")
		}
	}
}
