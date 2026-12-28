#!/usr/bin/env bash
# Read-only preflight for files Home Manager will manage on macOS.
set -euo pipefail
home=${1:?home directory required}
previous=${2:-}
relative_dir='Library/Application Support/Firefox'
approval="$home/.config/dotfiles/firefox-profile-migration-approved"
old_files=
if [[ -n "$previous" && -d "$previous/home-files" ]]; then
  old_files=$(cd "$previous/home-files" && pwd -P)
fi
for relative in profiles.ini Profiles/default/user.js; do
  file="$home/$relative_dir/$relative"
  [[ -e "$file" || -L "$file" ]] || continue
  # Match Home Manager's source path from the previous generation, not merely
  # a symlink into the Nix store or a manifest from the pending generation.
  if [[ -n "$old_files" && -L "$file" && -e "$old_files/$relative_dir/$relative" ]] &&
    [[ "$(readlink "$file")" == "$old_files/$relative_dir/$relative" ]]; then
    continue
  fi
  if [[ -f "$approval" && ! -L "$approval" ]]; then continue; fi
  echo "Unmanaged Firefox profile file: $relative. Quit Firefox, back up the profile, then create $approval as described in README.md before activation." >&2
  exit 1
done
