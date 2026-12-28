#!/usr/bin/env bash
# This check is a guardrail, not a substitute for checking changes before push.
set -euo pipefail
jq -e '.schemaVersion == 1 and .profile == "example" and .username == "dotfiles-ci" and .hostname == "dotfiles-ci" and .git == {name:"Dotfiles CI",email:"ci@example.invalid",publicSigningKey:""} and .sshHosts == {example:"example"} and .firefox == {skipTermsOfUse:false}' identity.json >/dev/null || {
  echo 'Public identity.json must remain a fictitious fixture.' >&2
  exit 1
}
if git ls-files | grep -Eq '(^|/)(personal\.json|[^/]*\.personal\.json|\.env|id_(rsa|ed25519)|keys\.txt|[^/]*\.agekey)$'; then
  echo 'A personal file or potential credential is tracked; do not publish it.' >&2
  exit 1
fi

# Only whole-file SOPS ciphertext is permitted in the encrypted backup folder.
while IFS= read -r -d '' file; do
  if [[ ! "$file" =~ ^personal/[a-z0-9][a-z0-9-]{0,47}\.json\.enc$ && "$file" != personal/firefox/addons.json.enc ]] ||
    [[ ! -f "$file" || -L "$file" ]] ||
    ! jq -e 'type == "object" and (keys == ["data","sops"]) and
      (.data | type == "string" and startswith("ENC[AES256_GCM,")) and
      (.sops.age | type == "array" and length > 0) and
      (.sops.mac | type == "string" and startswith("ENC[AES256_GCM,"))' "$file" >/dev/null; then
    echo 'Only whole-file SOPS age ciphertext may be tracked under personal/.' >&2
    exit 1
  fi
done < <(git ls-files -z -- personal/)
