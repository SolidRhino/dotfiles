#!/usr/bin/env bash
# Test the installed desktop package and CLI without opening the GUI.
set -euo pipefail
package=${1:?PromptShelf package or Home Manager home-path required}
version=$(jq -er .version nix/promptshelf-pins.json)
bin="$package/bin"
if [[ "$(uname -s)" == Darwin ]]; then
  codesign --verify --deep --strict -R='anchor apple generic and certificate leaf[subject.OU] = "WW6BFT3SN2"' "$package/Applications/PromptShelf.app"
else
  test -x "$bin/promptshelf-desktop"
  test -n "$(find -L "$package/share/applications" -name '*.desktop' -exec grep -El '^Exec=promptshelf-desktop([[:space:]]|$)' {} +)"
fi
state=$(mktemp -d)
trap 'rm -rf "$state"' EXIT
mkdir -p "$state/home" "$state/config" "$state/data" "$state/state" "$state/cache" "$state/library/templates"
cat > "$state/config/config.toml" <<CONFIG
[[library]]
name = "personal"
path = "$state/library"
personal = true
trusted = false
[agents]
allow_writes = false
CONFIG
cat > "$state/library/templates/check.md" <<'PROMPT'
---
id: check
title: Test prompt
---
Review {{change}}.
PROMPT
run_shelf() {
  (
    cd "$state"
    env -i HOME="$state/home" PATH="$bin:$PATH" XDG_CONFIG_HOME="$state/config" \
      XDG_DATA_HOME="$state/data" XDG_STATE_HOME="$state/state" XDG_CACHE_HOME="$state/cache" \
      PROMPTSHELF_CONFIG_DIR="$state/config" PROMPTSHELF_STATE_DIR="$state/state" \
      SHELF_NO_UPDATE_CHECK=1 "$bin/shelf" "$@"
  )
}
test "$(run_shelf --version)" = "shelf $version"
test "$(run_shelf fill check --var change=fixture)" = 'Review fixture.'
echo "PromptShelf desktop package and isolated CLI OK"
