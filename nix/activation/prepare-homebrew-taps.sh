#!/usr/bin/env bash
# Preview or preserve the old mutable tap directory before nix-homebrew links
# the fully declarative tap tree. No installed formula or cask is touched.
set -euo pipefail

mode=${1:?expected preview or migrate}
prefix=${2:?Homebrew prefix required}
[[ "$mode" == preview || "$mode" == migrate ]] || exit 2
library="$prefix/Library"
taps="$library/Taps"
fail() { printf 'Homebrew tap migration: %s\n' "$*" >&2; exit 1; }

[[ ! -L "$prefix" && ! -L "$library" ]] || fail "prefix or Library is a symlink; inspect manually."
[[ ! -e "$library" || -d "$library" ]] || fail "Library is not a directory."
if [[ -L "$taps" ]]; then
  target=$(readlink "$taps")
  # The upstream module creates an absolute symlink to a top-level Nix store
  # object. Refuse any other symlink rather than following or replacing it.
  [[ "$target" =~ ^/nix/store/[a-z0-9]{32}-[^/]+$ ]] ||
    fail "Taps is not a nix-homebrew-managed store symlink."
  echo "Homebrew taps already declaratively managed."
  exit 0
fi
if [[ ! -e "$taps" ]]; then
  echo "No existing tap directory to migrate."
  exit 0
fi
[[ -d "$taps" ]] || fail "Taps is not a directory."
if [[ "$mode" == preview ]]; then
  echo "Existing Homebrew taps will be moved intact to a Taps.pre-nix-* backup in $library."
  exit 0
fi
# A same-filesystem move preserves local tap commits, untracked data and
# permissions. Do not remove the backup, even if a later activation fails.
backup=$(mktemp -d "$library/Taps.pre-nix-XXXXXXXX")
if ! mv "$taps" "$backup/Taps"; then
  rmdir "$backup" 2>/dev/null || true
  fail "Could not preserve the old tap directory."
fi
echo "Old Homebrew taps preserved in $backup/Taps"
