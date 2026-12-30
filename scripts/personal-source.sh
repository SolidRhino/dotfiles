#!/usr/bin/env bash
# Materialize the exact public source plus the local non-secret identity. Never
# modify the checkout or allow CI's sample inventory to be activated locally.
set -euo pipefail
umask 077
personal=${DOTFILES_PERSONAL_FILE:-${XDG_CONFIG_HOME:-$HOME/.config}/nix-dotfiles/personal.json}
if [[ ! -f "$personal" ]]; then
  echo "Personal configuration missing; run dotfiles init and edit the private draft at $personal first." >&2
  exit 1
fi
# Protect against an accidentally tracked personal file, malformed lists or
# a fixture copied without editing the host. This file must never hold secrets.
state=$(mktemp -d)
trap 'rm -rf "$state"' EXIT
# Resolve the path before invoking Nix: a tracked personal file must not
# enter the store as part of the checkout just to build the validator.
# macOS need not have GNU realpath installed on a fresh machine.
resolve_file() (
  local path="$1" dir next count=0
  while [[ -L "$path" ]]; do
    ((count += 1))
    [[ "$count" -le 40 ]] || return 1
    dir=$(cd -P -- "$(dirname -- "$path")" && pwd -P)
    next=$(readlink "$path")
    if [[ "$next" == /* ]]; then path="$next"; else path="$dir/$next"; fi
  done
  dir=$(cd -P -- "$(dirname -- "$path")" && pwd -P)
  printf '%s/%s\n' "$dir" "$(basename -- "$path")"
)
repo=$(cd -P -- "$(git rev-parse --show-toplevel)" && pwd -P)
personal=$(resolve_file "$personal")
case "$personal" in
  "$repo"|"$repo/"*)
    echo "Personal configuration: keep the file outside the Git checkout" >&2
    exit 1 ;;
esac
# A hardlink could alias a tracked path even after resolving symlinks.
if links=$(stat -c '%h' "$personal" 2>/dev/null); then
  :
else
  links=$(stat -f '%l' "$personal")
fi
[[ "$links" == 1 ]] || {
  echo "Personal configuration: keep one private file, not a hardlink" >&2
  exit 1
}
nix run --no-update-lock-file --no-write-lock-file .#dotfiles -- _validate-personal \
  "$personal" "$repo" "$(id -un)" "$(uname -s)" "$state/personal.json"
source=$(nix flake metadata --option lazy-trees false --json --no-update-lock-file --no-write-lock-file . | jq -er .path)
[[ "$source" == /nix/store/* && -f "$source/flake.lock" && -f "$source/identity.json" ]]
cp -R "$source" "$state/source"
find "$state/source" -type d -exec chmod u+w {} +
chmod u+w "$state/source/identity.json"
# Copy the validated non-secret input to the local Nix store, along with the
# locked source. The hash now includes changes to personal.json as well.
cp "$state/personal.json" "$state/source/identity.json"
selected=$(nix store add-path "$state/source")
[[ "$selected" == /nix/store/* && -f "$selected/flake.lock" ]]
cmp -s "$source/flake.lock" "$selected/flake.lock"
cmp -s "$state/personal.json" "$selected/identity.json"
printf '%s\n' "$selected"
