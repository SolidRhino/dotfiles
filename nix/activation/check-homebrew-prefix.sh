#!/usr/bin/env bash
# Read-only classification of an existing prefix before nix-homebrew adoption.
set -euo pipefail

prefix=${1:?Homebrew prefix required}
fail() { printf 'Homebrew prefix check: %s\n' "$*" >&2; exit 1; }

# Never migrate a symlink/non-directory or an unrelated installation.
[[ ! -L "$prefix" ]] || fail "$prefix is a symlink; inspect it manually."
if [[ ! -e "$prefix" ]]; then
  printf 'fresh\n'
  exit 0
fi
[[ -d "$prefix" ]] || fail "$prefix is not a directory."
if [[ -f "$prefix/.managed_by_nix_darwin" ]]; then
  [[ -x "$prefix/bin/brew" && -L "$prefix/Library/Homebrew" ]] ||
    fail "managed installation is incomplete; inspect before activation."
  printf 'managed\n'
  exit 0
fi

if [[ ! -x "$prefix/bin/brew" ]]; then
  # Empty prefix is safe to initialize; do not adopt orphaned app/package data.
  contents=$(find "$prefix" -mindepth 1 -maxdepth 1 -print -quit)
  [[ -z "$contents" ]] || fail "prefix is not empty but brew is missing or not executable."
  printf 'fresh\n'
  exit 0
fi

# nix-homebrew autoMigrate removes Git-tracked implementation files, not
# installed packages/taps. Refuse nonstandard repositories or local edits.
[[ -d "$prefix/.git" && -r "$prefix/README.md" ]] ||
  fail "existing brew is not an official Apple Silicon repository."
grep -Eq '^#.*Homebrew' "$prefix/README.md" ||
  fail "existing repository does not look like Homebrew."
git_read() { git --no-optional-locks -c "safe.directory=$prefix" -C "$prefix" "$@"; }
origin=$(git_read config --get remote.origin.url) || fail "existing repository has no origin."
case "$origin" in
  https://github.com/Homebrew/brew|https://github.com/Homebrew/brew.git|git@github.com:Homebrew/brew.git|git@github.com:Homebrew/brew) ;;
  *) fail "existing repository origin is not the official Homebrew repository." ;;
esac
changed=$(git_read status --porcelain --untracked-files=no) || fail "cannot inspect tracked Homebrew files."
[[ -z "$changed" ]] || fail "tracked Homebrew files changed; preserve or revert them before migration."
# If the checkout has an upstream, refuse commits which exist only locally.
if git_read rev-parse --verify '@{u}' >/dev/null 2>&1; then
  ahead=$(git_read rev-list --count '@{u}..HEAD') || fail "cannot inspect local Homebrew commits."
  [[ "$ahead" == 0 ]] || fail "Homebrew contains commits not on its upstream; preserve them before migration."
fi
tracked_data=$(git_read ls-files -- Cellar Caskroom Frameworks Library/Taps etc var opt share) ||
  fail "cannot inspect tracked package files."
[[ -z "$tracked_data" ]] || fail "package/tap state is tracked in Git; refusing automatic migration."
printf 'existing\n'
