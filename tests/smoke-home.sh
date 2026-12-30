#!/usr/bin/env bash
# Test generated files and wrappers, never activate a Home Manager generation.
set -euo pipefail
generation=${1:?generation path required}
bin="$generation/home-path/bin"
files="$generation/home-files"
if [[ "$(uname -s)" == Darwin ]]; then
  manager=$(nix build --no-update-lock-file --no-link --print-out-paths .#dotfiles)
fi
state=$(mktemp -d)
export HOME="$state/home" XDG_CONFIG_HOME="$state/config"
export XDG_DATA_HOME="$state/data" XDG_STATE_HOME="$state/state" XDG_CACHE_HOME="$state/cache"
export PATH="$bin:$PATH" TERM=xterm-256color
trap '"$bin/tmux" -S "$state/tmux.sock" kill-server >/dev/null 2>&1 || true; rm -rf "$state"' EXIT
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME"
ln -s "$generation/home-path" "$HOME/.nix-profile"
ln -s "$XDG_CONFIG_HOME" "$HOME/.config"
mkdir -p "$XDG_CONFIG_HOME/fish"
# Home Manager emits absolute XDG paths for the fictitious CI account. Copy
# both generated Fish files and relocate just that fixture home into scratch;
# otherwise mise and other startup hooks may write outside the isolated HOME.
if [[ "$(uname -s)" == Darwin ]]; then fixture_home=/Users/dotfiles-ci; else fixture_home=/home/dotfiles-ci; fi
python3 - "$files/.config/fish/config.fish" "$XDG_CONFIG_HOME/fish/config.fish" \
  "$state/hm-session-vars.fish" "$fixture_home" "$HOME" <<'PY_FIXTURE'
from pathlib import Path
import re
import sys

original, config, session = map(Path, sys.argv[1:4])
fixture, home = sys.argv[4:]
text = original.read_text()
sources = re.findall(r"^source (/nix/store/[^\s]+/etc/profile\.d/hm-session-vars\.fish)$", text, re.MULTILINE)
if len(sources) != 1:
    sys.exit("Expected exactly one generated Fish session variables source")
variables = Path(sources[0]).read_text()
if fixture + "/" not in variables:
    sys.exit("Expected the fictitious public fixture home in generated Fish session variables")
session.write_text(variables.replace(fixture + "/", home + "/"))
config.write_text(text.replace(f"source {sources[0]}", f'source "{session}"').replace(fixture + "/", home + "/"))
PY_FIXTURE
# Mise must see the fixture's global config, not the actual account's home or
# parent directories. Copy only the generated config and start Fish in scratch.
mkdir -p "$XDG_CONFIG_HOME/mise"
install -m 600 "$files/.config/mise/config.toml" "$XDG_CONFIG_HOME/mise/config.toml"
(
  cd "$HOME"
  env -i HOME="$HOME" USER="$(id -un)" XDG_CONFIG_HOME="$XDG_CONFIG_HOME" XDG_DATA_HOME="$XDG_DATA_HOME" XDG_STATE_HOME="$XDG_STATE_HOME" XDG_CACHE_HOME="$XDG_CACHE_HOME" TERM="$TERM" PATH=/usr/bin:/bin:/usr/sbin:/sbin \
    MISE_GLOBAL_CONFIG_FILE="$XDG_CONFIG_HOME/mise/config.toml" \
    "$bin/fish" -lic 'command -q nvim; and command -q mise; and command -q git; and abbr --query g'
)
echo "Fish startup and PATH OK"

# Both platforms expose the CLI and desktop from the same package.
if [[ "$(uname -s)" == Darwin ]]; then
  codesign --verify --deep --strict "$generation/home-path/Applications/PromptShelf.app"
else
  test -x "$bin/promptshelf-desktop"
  test -n "$(find -L "$generation/home-path/share/applications" -name '*.desktop' -exec grep -El '^Exec=promptshelf-desktop([[:space:]]|$)' {} +)"
fi
export SHELF_NO_UPDATE_CHECK=1 PROMPTSHELF_CONFIG_DIR="$XDG_CONFIG_HOME/promptshelf" PROMPTSHELF_STATE_DIR="$XDG_STATE_HOME/promptshelf"
"$bin/shelf" --version | grep -E '^shelf [0-9]+\.[0-9]+\.[0-9]+$'
mkdir -p "$PROMPTSHELF_CONFIG_DIR" "$state/prompt-library/templates"
cat >"$PROMPTSHELF_CONFIG_DIR/config.toml" <<EOF_PROMPT
[[library]]
name = "personal"
path = "$state/prompt-library"
personal = true
trusted = false
[agents]
allow_writes = false
EOF_PROMPT
cat >"$state/prompt-library/templates/check.md" <<'EOF_PROMPT'
---
id: check
title: Test prompt
---
Review {{change}}.
EOF_PROMPT
test "$("$bin/shelf" fill check --var change=fixture)" = 'Review fixture.'
echo "PromptShelf desktop package and isolated CLI OK"

if [[ "$(uname -s)" == Darwin ]]; then
  # Other editors and agents still get the global commands former mise LSPs supplied.
  for command in bash-language-server fish-lsp gopls pyright typescript-language-server vscode-css-language-server vscode-html-language-server vscode-json-language-server vscode-eslint-language-server yaml-language-server; do
    test -x "$bin/$command"
  done
  echo "Global language servers OK"
  # Retain Docker/DDEV client tooling, not the removed local engines.
  for command in docker ddev; do
    test -x "$bin/$command"
  done
  for command in colima podman container; do
    test ! -x "$bin/$command"
  done
  echo "Docker client and DDEV retained; removed Nix engines absent"
  manifest="$files/.config/vscode/nix4vscode-extensions.json"
  test -f "$manifest"
  "$manager/bin/dotfiles" _vscode check "$(cat "$manifest")"
  echo "Pinned VS Code archives, IDs, versions and dependencies OK"
  bash tests/smoke-firefox.sh "$generation" "$manager/bin/dotfiles"
fi

# Load the actual generated fragments. No real tmux state or server is touched.
ln -s "$files/.config/tmux" "$XDG_CONFIG_HOME/tmux"
"$bin/tmux" -S "$state/tmux.sock" -f "$XDG_CONFIG_HOME/tmux/tmux.conf" new-session -d -s smoke /bin/sh
test "$("$bin/tmux" -S "$state/tmux.sock" show-options -gv prefix)" = C-a
test "$("$bin/tmux" -S "$state/tmux.sock" show-options -gv mouse)" = on
echo "tmux settings OK"

gitconfig="$files/.config/git/config"
test "$("$bin/git" config --file "$gitconfig" --get core.pager)" = delta
test "$("$bin/git" config --file "$gitconfig" --get pull.rebase)" = true
test "$("$bin/git" config --file "$gitconfig" --get gpg.format)" = ssh
echo "Git settings OK"

# The activation script references the generated YAML; copy only that data,
# not the activation script itself, to a writable isolated OMP config.
omp_config=$(grep -oE '/nix/store/[a-z0-9]+-omp-config\.yml' "$generation/activate" | sort -u)
test -f "$omp_config"
mkdir -p "$HOME/.omp/agent"
install -m 600 "$omp_config" "$HOME/.omp/agent/config.yml"
# Drop interactive agent environment variables so local smoke always reads
# the generated YAML copied into its temporary home.
test "$(env -i HOME="$HOME" XDG_CONFIG_HOME="$XDG_CONFIG_HOME" XDG_DATA_HOME="$XDG_DATA_HOME" \
  XDG_STATE_HOME="$XDG_STATE_HOME" XDG_CACHE_HOME="$XDG_CACHE_HOME" PATH="$PATH" TERM="$TERM" \
  "$bin/omp" config get symbolPreset | tr -d '"')" = nerd
echo "OMP config parser OK"
