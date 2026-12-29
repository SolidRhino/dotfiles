#!/usr/bin/env bash
# Resolve pinned casks/formulae using the actual built Brew implementation and
# tap closure in an isolated temporary prefix. Never activate or install into
# the runner's real Homebrew or user profile.
set -euo pipefail

generation=${1:?generation path required}
manager=$(nix build --no-update-lock-file --no-link --print-out-paths .#dotfiles)
hostname=$(jq -er .hostname identity.json)
cfg=".#darwinConfigurations.$hostname.config"
state=$(mktemp -d)
state=$(cd "$state" && pwd -P)
trap 'rm -rf "$state"' EXIT
nix eval --no-update-lock-file --raw "$cfg.system.activationScripts.homebrew.text" > "$state/activation"
setup=$(grep -oE '/nix/store/[a-z0-9]+-setup-homebrew' "$state/activation" | sort -u)
test -f "$setup"
brew_code=$(grep -oE '/nix/store/[a-z0-9]+-[^"/ ]+/Library/Homebrew' "$setup" | sort -u)
taps_env=$(grep -oE '/nix/store/[a-z0-9]+-taps-env' "$setup" | sort -u)
brew_wrapper=$(grep -oE '/nix/store/[a-z0-9]+-brew"' "$setup" | sed 's/"$//' | sort -u)
test -d "$brew_code"
test -d "$taps_env"
test -x "$brew_wrapper"

prefix="$state/prefix"
mkdir -p "$prefix/bin" "$prefix/Cellar" "$prefix/Caskroom" "$prefix/Library/.homebrew-is-managed-by-nix/.git" "$state/home"
touch "$prefix/Library/.homebrew-is-managed-by-nix/.git/HEAD"
ln -s "$brew_code" "$prefix/Library/Homebrew"
ln -s "$taps_env" "$prefix/Library/Taps"
# The upstream generated wrapper has an explicit prefix and store executable.
# Repoint only this temporary copy, not the actual built wrapper or runner Brew.
sed -e "s|/opt/homebrew|$prefix|g" -e "s|$brew_wrapper|$prefix/bin/brew|g" "$brew_wrapper" > "$prefix/bin/brew"
chmod +x "$prefix/bin/brew"
# Ignore settings from an interactive Homebrew shell (including custom cache,
# log and configuration paths); only the temporary prefix may be used.
while IFS= read -r name; do unset "$name"; done < <(compgen -v HOMEBREW_ || true)
export HOME="$state/home" XDG_CONFIG_HOME="$state/config"
export XDG_DATA_HOME="$state/data" XDG_STATE_HOME="$state/state" XDG_CACHE_HOME="$state/cache"
export HOMEBREW_NO_ANALYTICS=1 HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_FROM_API=1
# Homebrew refuses a prefix inside HOMEBREW_TEMP. On a personal Mac, the
# mktemp root itself may be below Homebrew's default temporary directory.
mkdir -p "$state/tmp"
export HOMEBREW_CACHE="$state/cache" HOMEBREW_LOGS="$state/logs" HOMEBREW_TEMP="$state/tmp"
brew="$prefix/bin/brew"
test "$("$brew" --prefix)" = "$prefix"
nix eval --no-update-lock-file --json "$cfg" --apply 'c: {
  taps = map (t: t.name) c.homebrew.taps;
  casks = map (p: p.name) c.homebrew.casks;
  brews = map (p: p.name) c.homebrew.brews;
}' > "$state/inventory.json"
"$brew" tap | LC_ALL=C sort > "$state/tapped"
jq -r '.taps[]' "$state/inventory.json" | LC_ALL=C sort > "$state/expected-taps"
diff -u "$state/expected-taps" "$state/tapped"
# Trust exactly the qualified packages in the isolated user config, not taps.
while IFS= read -r cask; do
  if [[ "$cask" == */* ]]; then "$brew" trust --cask "$cask"; fi
done < <(jq -r '.casks[]' "$state/inventory.json")
casks=()
while IFS= read -r cask; do casks+=("$cask"); done < <(jq -r '.casks[]' "$state/inventory.json")
brews=()
while IFS= read -r formula; do
  if [[ "$formula" == */* ]]; then "$brew" trust --formula "$formula"; fi
  brews+=("$formula")
done < <(jq -r '.brews[]' "$state/inventory.json")
"$brew" info --json=v2 --cask "${casks[@]}" > "$state/casks.json"
"$brew" info --json=v2 --formula "${brews[@]}" > "$state/formulae.json"
test "$(jq '.casks | length' "$state/casks.json")" = "${#casks[@]}"
test "$(jq '.formulae | length' "$state/formulae.json")" = "${#brews[@]}"
echo "Actual pinned Brew resolved ${#casks[@]} casks and ${#brews[@]} formulae in its isolated immutable tap tree"

# Test exactly the VS Code editor build and VSIX files selected by the lock.
bash tests/smoke-vscode.sh \
  "$generation/home-files/.config/vscode/nix4vscode-extensions.json" "$state/casks.json" "$manager/bin/dotfiles"

# Setapp fixture tests run natively as part of the packaged manager build.
