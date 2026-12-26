#!/usr/bin/env bash
# This check is a guardrail, not a substitute for checking changes before push.
set -euo pipefail
jq -e '.profile == "example" and .username == "dotfiles-ci" and .hostname == "dotfiles-ci" and .git == {name:"Dotfiles CI",email:"ci@example.invalid",publicSigningKey:""} and .sshHosts == {example:"example"}' identity.json >/dev/null || {
  echo 'Public identity.json must remain a fictitious fixture.' >&2
  exit 1
}
if git ls-files | grep -Eq '(^|/)(personal\.json|[^/]*\.personal\.json|\.env|id_(rsa|ed25519))$'; then
  echo 'A personal file or potential credential is tracked; do not publish it.' >&2
  exit 1
fi
