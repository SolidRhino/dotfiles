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
  if bash "$guard" --staged >"$work/guard.log" 2>&1; then
    echo "Expected public-fixture guard rejection: $1" >&2
    exit 1
  fi
}

# A valid working tree must not hide an invalid staged identity.
jq '.profile = "personal"' identity.json > invalid.json
mv invalid.json identity.json
git add identity.json
cp -- "$root/identity.json" identity.json
reject_guard staged-identity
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
  reject_guard unexpected-homebrew
done
git add identity.json

mkdir personal
printf 'not encrypted\n' > personal/machine.json.enc
git add personal/machine.json.enc
reject_guard plaintext-backup
git rm -q -f personal/machine.json.enc

printf 'synthetic data\n' > .env.local
git add .env.local
reject_guard dotenv
git rm -q -f .env.local

ln -s ../identity.json personal.json
git add personal.json
reject_guard symlink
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
git commit -qm "synthetic scanner test"
git rm -q dummy.txt
git commit -qm "remove synthetic match"
reject_scan history
echo "Privacy regression tests passed."
