#!/usr/bin/env bash
# Start the actual installed wrapped editor in isolation and make failures
# actionable even when a plugin swallows its startup messages.
set -euo pipefail
nvim=${1:?wrapped Neovim path required}
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
state=$(mktemp -d)
trap 'rm -rf "$state"' EXIT
export HOME="$state/home" XDG_CONFIG_HOME="$state/config"
export XDG_DATA_HOME="$state/data" XDG_STATE_HOME="$state/state" XDG_CACHE_HOME="$state/cache"
export DOTFILES_NVIM_SMOKE="$script_dir/smoke-nixvim.lua"
mkdir -p "$HOME/Documents" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"

"$nvim" --version | sed -n '1,3p'
if "$nvim" --headless -i NONE -n "-V1$state/verbose.log" \
  '+lua dofile(vim.env.DOTFILES_NVIM_SMOKE)' '+qa!'; then
  echo "Nixvim startup, Obsidian and Refine checks OK"
else
  status=$?
  printf 'Nixvim smoke test exited %s\n' "$status" >&2
  if [[ -s "$state/verbose.log" ]]; then
    echo "Last 100 lines of isolated Neovim startup log:" >&2
    tail -n 100 "$state/verbose.log" >&2
  fi
  exit "$status"
fi
