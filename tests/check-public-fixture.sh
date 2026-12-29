#!/usr/bin/env bash
# Validate either the tracked working tree (normal checks) or the real Git
# index (pre-commit). Never echo file contents, names, or parser diagnostics.
set -euo pipefail

staged=false
case "${1:-}" in
  '') ;;
  --staged) staged=true ;;
  *) echo 'Usage: check-public-fixture.sh [--staged]' >&2; exit 2 ;;
esac
[[ "$#" -le 1 ]] || exit 2

repo=$(git rev-parse --show-toplevel)
cd "$repo"
read_file() {
  if $staged; then
    git cat-file blob ":$1" 2>/dev/null
  else
    [[ -f "$1" && ! -L "$1" ]] && cat -- "$1" 2>/dev/null
  fi
}

# Ordinary jq objects silently collapse duplicate names before the allowlist
# sees them. Inspect the same parser's stream before reconstructing values.
# A leaf opens any remaining member paths, and an end marker closes its
# parent container. Remember complete object member paths (including array
# indices), so equally named members in separate objects are allowed.
validate_json() {
  jq -ne --stream '
    def unique_stream:
      foreach inputs as $event (
        {depth: 0, seen: {}};
        ($event[0] | length) as $length |
        if ($event | length) == 2 then
          reduce range(.depth; $length) as $i (.;
            if ($event[0][$i] | type) == "string" then
              ($event[0][0:($i + 1)] | tojson) as $key |
              if (.seen | has($key)) then error("Duplicate JSON member")
              else .seen[$key] = true end
            else . end
          ) |
          .depth = ([0, $length - 1] | max)
        else
          .depth = ([0, $length - 2] | max)
        end;
        $event
      );
    [fromstream(unique_stream)] | '"$1"
}

# The fixture inventory is synthetic too. Intentional fixture changes must
# update this exact allowlist in the same commit.
if ! read_file identity.json | validate_json 'length == 1 and (.[0] |
  (keys == ["firefox", "git", "homebrew", "hostname", "profile", "schemaVersion", "sshHosts", "username"]) and
  .schemaVersion == 1 and .profile == "example" and
  .username == "dotfiles-ci" and .hostname == "dotfiles-ci" and
  .git == {name:"Dotfiles CI",email:"ci@example.invalid",publicSigningKey:""} and
  .sshHosts == {example:"example"} and .firefox == {skipTermsOfUse:false} and
  .homebrew == {
    casks:["1password","1password-cli","ghostty","orbstack","refine","setapp","visual-studio-code","xykong/tap/flux-markdown"],
    setappApps:["Example app"],
    masApps:{}
  })
' >/dev/null 2>&1; then
  echo 'Public identity.json must remain a fictitious fixture.' >&2
  exit 1
fi

# NUL-terminated index records handle unusual paths safely; pipefail also
# rejects a failed Git invocation instead of treating it as an empty index.
git ls-files --stage -z | while IFS= read -r -d '' record; do
  metadata=${record%%$'\t'*}
  file=${record#*$'\t'}
  mode=${metadata%% *}
  [[ "${metadata##* }" == 0 ]] || {
    echo 'Unmerged index: cannot validate the public fixture.' >&2
    exit 1
  }
  case "${file##*/}" in
    personal.json|*.personal.json|.env|.env.*|id_rsa|id_ed25519|keys.txt|*.agekey)
      echo 'A personal file or potential credential is tracked; do not publish it.' >&2
      exit 1 ;;
  esac
  case "$file" in
    identity.json)
      [[ "$mode" == 100644 || "$mode" == 100755 ]] || {
        echo 'Public identity.json must be a regular file.' >&2
        exit 1
      } ;;
    personal/*)
      # Read only approved paths; reject symlinks before inspecting contents.
      if [[ ! "$file" =~ ^personal/[a-z0-9][a-z0-9-]{0,47}\.json\.enc$ && "$file" != personal/firefox/addons.json.enc ]] ||
        [[ "$mode" != 100644 && "$mode" != 100755 ]] ||
        { ! $staged && [[ -L personal || -L personal/firefox ]]; } ||
        ! read_file "$file" | validate_json '
          def cipher:
            type == "string" and
            test("^ENC\\[AES256_GCM,data:[A-Za-z0-9+/=]+,iv:[A-Za-z0-9+/=]+,tag:[A-Za-z0-9+/=]+,type:str\\]$");
          def recipient:
            type == "object" and keys == ["enc","recipient"] and
            (.recipient | type == "string" and test("^age1[0-9a-z]+$")) and
            (.enc | type == "string" and test("^-----BEGIN AGE ENCRYPTED FILE-----\\n([A-Za-z0-9+/=]+\\n)+-----END AGE ENCRYPTED FILE-----\\n?$"));
          length == 1 and (.[0] |
            type == "object" and keys == ["data","sops"] and
            (.data | cipher) and
            (.sops | type == "object" and keys == ["age","lastmodified","mac","version"] and
              (.age | type == "array" and length > 0 and all(.[]; recipient)) and
              (.lastmodified | type == "string" and test("^[0-9T:Z.-]+$")) and
              (.version | type == "string" and test("^[0-9]+\\.[0-9]+\\.[0-9]+$")) and
              (.mac | cipher)))
        ' >/dev/null 2>&1; then
        echo 'Only whole-file SOPS age ciphertext may be tracked under personal/.' >&2
        exit 1
      fi ;;
  esac
done
