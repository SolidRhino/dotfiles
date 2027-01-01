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
sops_smoke=$(pwd)/tests/smoke-sops-editor.py
(
  cd "$HOME"
  env -i HOME="$HOME" USER="$(id -un)" XDG_CONFIG_HOME="$XDG_CONFIG_HOME" XDG_DATA_HOME="$XDG_DATA_HOME" XDG_STATE_HOME="$XDG_STATE_HOME" XDG_CACHE_HOME="$XDG_CACHE_HOME" TERM="$TERM" PATH=/usr/bin:/bin:/usr/sbin:/sbin \
    MISE_GLOBAL_CONFIG_FILE="$XDG_CONFIG_HOME/mise/config.toml" DOTFILES_SOPS_SMOKE="$sops_smoke" \
    "$bin/fish" -lic 'command -q nvim; and command -q mise; and command -q git; and abbr --query g; and python3 "$DOTFILES_SOPS_SMOKE"'
)
echo "Fish startup and PATH OK"

bash tests/smoke-promptshelf.sh "$generation/home-path"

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
  python3 -B tests/test-mackup.py --generated-home "$files"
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
# Exercise the generated edit binding without opening a popup or an editor.
# The tmux server above verifies the real config parser; a stub verifies that
# the shell command supplies the selected file as one literal argument.
python3 - "$files/.config/tmux/conf.d/40-bindings.conf" "$state" <<'PY_TMUX'
from pathlib import Path
import os
import shlex
import subprocess
import sys

bindings, state = map(Path, sys.argv[1:])
command, = (shlex.split(line)[-1] for line in bindings.read_text().splitlines()
            if line.startswith("bind e run-shell -b "))
stub = state / "tmux"
stub.write_text('#!/bin/sh\nprintf "%s\\n" "$@"\n')
stub.chmod(0o700)
env = dict(os.environ, PATH=f"{state}:/usr/bin:/bin")
env.pop("DOTFILES_DIR", None)
def invoke():
    return subprocess.check_output(["/bin/sh", "-c", command], env=env, text=True).splitlines()

for checkout in (Path(env["HOME"]) / "Code/dotfiles", state / "other checkout; literal"):
    if checkout != Path(env["HOME"]) / "Code/dotfiles":
        env["DOTFILES_DIR"] = str(checkout)
    target = checkout / "home/modules/tmux.nix"
    target.parent.mkdir(parents=True)
    target.touch()
    assert invoke() == ["display-popup", "-E", "-w", "90%", "-h", "90%", "nvim", "--", str(target)]
    target.unlink()
    assert invoke()[0] == "display-message"
PY_TMUX
echo "tmux settings OK"

gitconfig="$files/.config/git/config"
test "$("$bin/git" config --file "$gitconfig" --get core.pager)" = delta
test "$("$bin/git" config --file "$gitconfig" --get pull.rebase)" = true
test "$("$bin/git" config --file "$gitconfig" --get gpg.format)" = ssh
test "$("$bin/git" config --file "$gitconfig" --get commit.gpgsign)" = false
signer=$("$bin/git" config --file "$gitconfig" --get gpg.ssh.program)
sshconfig="$files/.ssh/config"
# -G parses configuration without connecting to a host. Darwin uses its
# system SSH client; Linux can use the generated Home Manager client.
ssh=$(PATH="$bin:/usr/bin:/bin" command -v ssh)
settings=$("$ssh" -G -F "$sshconfig" example 2>/dev/null)
grep -qx 'user example' <<<"$settings"
if [[ "$(uname -s)" == Darwin ]]; then
  test "$signer" = /Applications/1Password.app/Contents/MacOS/op-ssh-sign
  grep -Fq 'Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock' <<<"$settings"
else
  test "${signer##*/}" = ssh-keygen
  test -x "$signer"
  if grep -qi '^[[:space:]]*IdentityAgent ' "$sshconfig"; then
    echo 'Unexpected hardcoded SSH agent on Linux' >&2
    exit 1
  fi
fi
echo "Git settings OK"

# The activation script references the generated YAML; copy only that data,
# not the activation script itself, to a writable isolated OMP config.
omp_config=$(grep -oE '/nix/store/[a-z0-9]+-omp-config\.yml' "$generation/activate" | sort -u)
test -f "$omp_config"
mkdir -p "$HOME/.omp/agent"
install -m 600 "$omp_config" "$HOME/.omp/agent/config.yml"
# Drop interactive agent environment variables so local smoke always reads
# the generated YAML copied into its temporary home.
omp_config_get() {
  env -i HOME="$HOME" XDG_CONFIG_HOME="$XDG_CONFIG_HOME" XDG_DATA_HOME="$XDG_DATA_HOME" \
    XDG_STATE_HOME="$XDG_STATE_HOME" XDG_CACHE_HOME="$XDG_CACHE_HOME" PATH="$PATH" TERM="$TERM" \
    "$bin/omp" config get "$1" | tr -d '"'
}
test "$(omp_config_get symbolPreset)" = nerd
test "$(omp_config_get dev.autoqa)" = false
test "$(omp_config_get dev.autoqaConsent)" = denied
echo "OMP config parser OK"
python3 tests/smoke-mcp-nixos.py "$generation/home-path"
