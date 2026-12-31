#!/usr/bin/env bash
# Native smoke: download and verify the exact pinned official cask archive,
# exercise the real CLI against a disposable, writable default profile.
set -euo pipefail

manifest="${1:?VS Code manifest required}"
casks="${2:?resolved pinned cask metadata required}"
manager=${3:-}
if [[ -z "$manager" ]]; then
  manager_path=$(nix build --no-update-lock-file --no-link --print-out-paths .#dotfiles)
  manager="$manager_path/bin/dotfiles"
fi
[[ "$(uname -s)" == Darwin && "$(uname -m)" == arm64 ]] || {
  echo "This VS Code installation smoke test requires native Apple Silicon macOS" >&2
  exit 1
}
state=$(mktemp -d)
state=$(cd "$state" && pwd -P)
trap 'rm -rf "$state"' EXIT

cask=$(jq -ce '[.casks[] | select(.token == "visual-studio-code")] |
  if length == 1 then .[0] else error("Expected exactly one VS Code cask") end' "$casks")
version=$(jq -er '.version' <<<"$cask")
hash=$(jq -er '.sha256 | select(type == "string" and test("^[a-f0-9]{64}$"))' <<<"$cask")
url=$(jq -er '.url' <<<"$cask")
test "$version" = "$(jq -er '.editorVersion' "$manifest")"
test "$url" = "https://update.code.visualstudio.com/$version/darwin-arm64/stable"

# Already-built VSIX archives are held in the Nix store. Allow space for their
# uncompressed copies, a second copy during install, the app and scratch files.
# Fail explicitly on real runner capacity shortage, never attest a skipped test.
python3 - "$state" "$manifest" <<'PY'
import json
from pathlib import Path
import shutil
import sys
import zipfile

manifest = json.loads(Path(sys.argv[2]).read_text())
size = 0
for extension in manifest["extensions"]:
    with zipfile.ZipFile(extension["vsix"]) as archive:
        size += sum(member.file_size for member in archive.infolist())
needed = 2 * size + 2 * 1024**3
free = shutil.disk_usage(sys.argv[1]).free
if free < needed:
    sys.exit(f"Insufficient runner disk for isolated VS Code smoke: {free // 2**20} MiB free, {needed // 2**20} MiB needed")
print(f"VS Code smoke disk: {free // 2**20} MiB available")
PY

curl -fLsS --proto '=https' --proto-redir '=https' --retry 2 --max-time 180 \
  "$url" -o "$state/vscode.zip"
printf '%s  %s\n' "$hash" "$state/vscode.zip" | shasum -a 256 -c -
mkdir "$state/app"
ditto -x -k "$state/vscode.zip" "$state/app"
rm "$state/vscode.zip"
app="$state/app/Visual Studio Code.app"
codesign --verify --deep --strict "$app"
codesign --display --verbose=4 "$app" 2>&1 | grep -Fx 'TeamIdentifier=UBF8T346G9'

export HOME="$state/home" XDG_CONFIG_HOME="$state/config"
export XDG_DATA_HOME="$state/data" XDG_STATE_HOME="$state/state" XDG_CACHE_HOME="$state/cache"
export DOTFILES_VSCODE_BINARY="$app/Contents/Resources/app/bin/code"
export DOTFILES_VSCODE_DATA="$state/user-data" DOTFILES_VSCODE_EXTENSIONS="$state/extensions"
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_STATE_HOME" "$XDG_CACHE_HOME" \
  "$DOTFILES_VSCODE_DATA/User" "$DOTFILES_VSCODE_DATA/tmp" "$DOTFILES_VSCODE_EXTENSIONS"
cat > "$DOTFILES_VSCODE_DATA/User/settings.json" <<'JSON'
{"telemetry.telemetryLevel":"off","extensions.autoUpdate":false,"extensions.autoCheckUpdates":false,"update.mode":"none"}
JSON
# Every invocation by the actual reconciliation script must target the scratch
# profile. Mirror the bundle CLI layout and verified editor metadata so the
# profile and version guards read the same product.json and Info.plist as the
# downloaded, checksum- and signature-verified official app.
fixture_contents="$state/fixture/Visual Studio Code.app/Contents"
fixture_cli="$fixture_contents/Resources/app/bin/code"
mkdir -p "$(dirname "$fixture_cli")"
cp "$app/Contents/Info.plist" "$fixture_contents/Info.plist"
cp "$app/Contents/Resources/app/product.json" "$fixture_contents/Resources/app/product.json"
cat > "$fixture_cli" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
# In a local VS Code terminal, VSCODE_IPC_HOOK_CLI can route to a live
# editor instead of the downloaded app. Drop all inherited editor variables.
exec env -i HOME="$HOME" XDG_CONFIG_HOME="$XDG_CONFIG_HOME" \
  XDG_DATA_HOME="$XDG_DATA_HOME" XDG_STATE_HOME="$XDG_STATE_HOME" XDG_CACHE_HOME="$XDG_CACHE_HOME" \
  TMPDIR="$DOTFILES_VSCODE_DATA/tmp" PATH=/usr/bin:/bin:/usr/sbin:/sbin \
  "$DOTFILES_VSCODE_BINARY" --user-data-dir "$DOTFILES_VSCODE_DATA" \
  --extensions-dir "$DOTFILES_VSCODE_EXTENSIONS" "$@"
SH
chmod +x "$fixture_cli"
reported=$("$fixture_cli" --version)
test "$(sed -n '1p' <<<"$reported")" = "$version"
test -z "$("$fixture_cli" --list-extensions --show-versions)"
plan=$("$manager" _vscode plan "$(cat "$manifest")" --user "$(id -un)" --cli "$fixture_cli")
test "$(jq '.install | length' <<<"$plan")" = "$(jq '.extensions | length' "$manifest")"
# An incompatible pin must refuse apply before touching the scratch profile.
wrong_manifest=$(jq '.editorVersion = "0.0.0"' "$manifest")
if "$manager" _vscode apply "$wrong_manifest" --user "$(id -un)" --cli "$fixture_cli" <<<"$plan" >"$state/wrong-editor.log" 2>&1; then
  echo "Unexpected success with an incompatible VS Code editor" >&2
  exit 1
fi
grep -Fq 'does not match pinned version' "$state/wrong-editor.log"
test -z "$("$fixture_cli" --list-extensions --show-versions)"
"$manager" _vscode apply "$(cat "$manifest")" --user "$(id -un)" --cli "$fixture_cli" <<<"$plan"
plan=$("$manager" _vscode plan "$(cat "$manifest")" --user "$(id -un)" --cli "$fixture_cli")
jq -e '(.install | length) == 0 and (.remove | length) == 0' <<<"$plan" >/dev/null

# Ensure the installed extensions are real writable directories, rather than
# Nix-store symlinks. Some proprietary/native extensions require this.
python3 - "$manifest" "$DOTFILES_VSCODE_EXTENSIONS" <<'PY'
import json
import os
from pathlib import Path
import sys

manifest = json.loads(Path(sys.argv[1]).read_text())
expected = {entry["id"].lower(): entry["version"] for entry in manifest["extensions"]}
actual = {}
for path in Path(sys.argv[2]).iterdir():
    if not (path / "package.json").is_file():
        continue
    if path.is_symlink() or not os.access(path, os.W_OK):
        sys.exit(f"Extension directory is not writable: {path.name}")
    package = json.loads((path / "package.json").read_text())
    actual[f"{package['publisher']}.{package['name']}".lower()] = package["version"]
if actual != expected:
    sys.exit("Installed writable extension directories differ from the pinned manifest")
print(f"Official VS Code CLI installed and listed all {len(expected)} pinned extensions in the isolated writable profile.")
PY
