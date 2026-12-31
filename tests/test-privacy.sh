#!/usr/bin/env bash
# Test index semantics and history scanning with an entirely synthetic repo.
# No real credentials or private backup data are needed.
set -euo pipefail
scanner=${1:?Usage: test-privacy.sh /path/to/privacy-scan}
root=$(cd "$(dirname "$0")/.." && pwd -P)
guard="$root/tests/check-public-fixture.sh"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
git init -q "$work/repo"
cd "$work/repo"
git config user.name "Privacy fixture"
git config user.email "fixture@example.invalid"
git config commit.gpgsign false
git config core.hooksPath /dev/null

cp -- "$root/identity.json" identity.json
git add identity.json
bash "$guard" --staged

reject_guard() {
  local scenario=$1
  shift
  if bash "$guard" "$@" >"$work/guard.log" 2>&1; then
    echo "Expected public-fixture guard rejection: $scenario" >&2
    exit 1
  fi
  if grep -Fq -- 'synthetic-private-marker' "$work/guard.log" ||
    grep -Fq -- 'personal/machine.json.enc' "$work/guard.log"; then
    echo "Public-fixture guard did not redact the synthetic finding." >&2
    exit 1
  fi
}

# Independently verify the tracked working tree and real staged Git blob.
# Keep the other version valid so one cannot accidentally mask the other.
reject_invalid_json() {
  local scenario=$1 file=$2 valid=$3
  cp -- "$work/duplicate.json" "$file"
  reject_guard "$scenario-working-tree"
  bash "$guard" --staged
  git add -- "$file"
  cp -- "$valid" "$file"
  reject_guard "$scenario-staged" --staged
  bash "$guard"
  git add -- "$file"
}

# A valid working tree must not hide an invalid staged identity.
jq '.profile = "personal"' identity.json > invalid.json
mv invalid.json identity.json
git add identity.json
cp -- "$root/identity.json" identity.json
reject_guard staged-identity --staged
git add identity.json

# A syntactically valid example profile cannot contain a private app inventory
# or extra metadata. Test each independently while keeping the public fields.
for filter in \
  '.homebrew.casks += ["unexpected-cask"]' \
  '.homebrew.setappApps += ["Unexpected fixture app"]' \
  '.homebrew.masApps = {"Unexpected fixture app": 123}' \
  '.homebrew.unexpected = "synthetic metadata"'; do
  jq "$filter" "$root/identity.json" > identity.json
  git add identity.json
  cp -- "$root/identity.json" identity.json
  reject_guard unexpected-homebrew --staged
done
git add identity.json

# Duplicate members are invalid even if the last value matches the public
# allowlist. Include differently escaped names and distinct nested subtrees.
jq -c . "$root/identity.json" > "$work/valid-identity.json"
sed 's/"username":/"username":"synthetic-private-marker","username":/' "$work/valid-identity.json" > "$work/duplicate.json"
reject_invalid_json duplicate-username identity.json "$work/valid-identity.json"
sed 's/"username":/"\\u0075sername":"synthetic-private-marker","username":/' "$work/valid-identity.json" > "$work/duplicate.json"
reject_invalid_json duplicate-escaped-username identity.json "$work/valid-identity.json"
sed 's/"name":/"name":"synthetic-private-marker","name":/' "$work/valid-identity.json" > "$work/duplicate.json"
reject_invalid_json duplicate-nested-name identity.json "$work/valid-identity.json"
sed 's/"homebrew":/"homebrew":{"private":"synthetic-private-marker"},"homebrew":/' "$work/valid-identity.json" > "$work/duplicate.json"
reject_invalid_json duplicate-homebrew-object identity.json "$work/valid-identity.json"
sed 's/"homebrew":/"homebrew":{},"homebrew":/' "$work/valid-identity.json" > "$work/duplicate.json"
reject_invalid_json duplicate-empty-then-nonempty-object identity.json "$work/valid-identity.json"
sed 's/"masApps":{}/"masApps":{"private":"synthetic-private-marker"},"masApps":{}/' "$work/valid-identity.json" > "$work/duplicate.json"
reject_invalid_json duplicate-nonempty-then-empty-object identity.json "$work/valid-identity.json"
{ cat "$work/valid-identity.json"; printf '{}\n'; } > "$work/duplicate.json"
reject_invalid_json multiple-root-values identity.json "$work/valid-identity.json"
{ cat "$work/valid-identity.json"; printf '{"synthetic-private-marker":\n'; } > "$work/duplicate.json"
reject_invalid_json malformed-trailing-json identity.json "$work/valid-identity.json"
: > "$work/duplicate.json"
reject_invalid_json empty-json identity.json "$work/valid-identity.json"

# A structurally valid but entirely synthetic envelope. Two recipients have
# equal member names in different array objects; that is not a duplicate.
mkdir personal
jq -cn '
  def cipher: "ENC[AES256_GCM,data:AA==,iv:AA==,tag:AA==,type:str]";
  def recipient: {
    enc:"-----BEGIN AGE ENCRYPTED FILE-----\nAA==\n-----END AGE ENCRYPTED FILE-----\n",
    recipient:"age1synthetic"
  };
  {data:cipher,sops:{age:[recipient,recipient],lastmodified:"2000-01-01T00:00:00Z",
                    mac:cipher,version:"3.1.1"}}
' > "$work/valid-envelope.json"
cp -- "$work/valid-envelope.json" personal/machine.json.enc
git add personal/machine.json.enc
bash "$guard"
bash "$guard" --staged
sed 's/"data":/"data":"synthetic-private-marker","data":/' "$work/valid-envelope.json" > "$work/duplicate.json"
reject_invalid_json duplicate-ciphertext-data personal/machine.json.enc "$work/valid-envelope.json"
sed 's/"sops":/"sops":{"private":"synthetic-private-marker"},"sops":/' "$work/valid-envelope.json" > "$work/duplicate.json"
reject_invalid_json duplicate-sops-object personal/machine.json.enc "$work/valid-envelope.json"
sed 's/"mac":/"mac":"synthetic-private-marker","mac":/' "$work/valid-envelope.json" > "$work/duplicate.json"
reject_invalid_json duplicate-nested-mac personal/machine.json.enc "$work/valid-envelope.json"
sed 's/"recipient":/"recipient":"synthetic-private-marker","recipient":/' "$work/valid-envelope.json" > "$work/duplicate.json"
reject_invalid_json duplicate-array-recipient personal/machine.json.enc "$work/valid-envelope.json"
sed 's/"age":/"age":[],"age":/' "$work/valid-envelope.json" > "$work/duplicate.json"
reject_invalid_json duplicate-empty-then-nonempty-array personal/machine.json.enc "$work/valid-envelope.json"
sed 's/],"lastmodified":/],"age":[],"lastmodified":/' "$work/valid-envelope.json" > "$work/duplicate.json"
reject_invalid_json duplicate-nonempty-then-empty-array personal/machine.json.enc "$work/valid-envelope.json"
git rm -q -f personal/machine.json.enc

mkdir -p personal
printf 'not encrypted\n' > personal/machine.json.enc
git add personal/machine.json.enc
reject_guard plaintext-backup --staged
git rm -q -f personal/machine.json.enc

printf 'synthetic data\n' > .env.local
git add .env.local
reject_guard dotenv --staged
git rm -q -f .env.local

ln -s ../identity.json personal.json
git add personal.json
reject_guard symlink --staged
git rm -q -f personal.json

# Build a dummy match at runtime; do not put a complete token in this script.
# The token is syntactically valid but wholly fabricated and never verified.
token="ghp_$(printf '%s%s%s%s' 'Za9Fq2WmB' 'c4Kp7Rj8T' 'v3Hy6Nd1X' '0u5LrEeSs')"
git commit -qm base
"$scanner" staged >"$work/scan.log" 2>&1
"$scanner" history >"$work/scan.log" 2>&1

printf 'api_key = "%s"\n' "$token" > dummy.txt
git add dummy.txt
reject_scan() {
  if "$scanner" "$1" >"$work/scan.log" 2>&1; then
    echo "Expected scanner rejection: $1" >&2
    exit 1
  fi
  if grep -Fq -- "$token" "$work/scan.log"; then
    echo "Scanner did not redact the synthetic finding." >&2
    exit 1
  fi
}
reject_scan staged

# Lockfile updates publish with GITHUB_TOKEN, so verify the same scanner
# recognizes a fabricated credential in the actual lockfile path.
git reset -q HEAD -- dummy.txt
printf '{"nodes":{"fixture":{"locked":{"private":"%s"}}}}\n' "$token" > flake.lock
git add flake.lock
reject_scan staged
git rm -q -f flake.lock
git add dummy.txt

git commit -qm "synthetic scanner test"
git rm -q dummy.txt
git commit -qm "remove synthetic match"
reject_scan history
echo "Privacy regression tests passed."
