#!/usr/bin/env bash
# Exercise the real preview/switch entry point with inert fake nh and Brew.
set -euo pipefail
repo=$(pwd -P)
manager=$(nix build --no-update-lock-file --no-link --print-out-paths .#dotfiles)
script="$manager/bin/dotfiles"
state=$(mktemp -d)
trap 'rm -rf "$state"' EXIT
# Verify the real immutable flake reference evaluates the actual candidate
# Brewfile without invoking brew or activating macOS.
source_path=$(nix flake metadata --option lazy-trees false --json --no-update-lock-file --no-write-lock-file . | jq -er .path)
echo "Materialized immutable flake source: $source_path"
cmp flake.lock "$source_path/flake.lock"
host=$(jq -er .hostname "$source_path/identity.json")
nix eval --no-update-lock-file --raw "path:$source_path#darwinConfigurations.$host.config.homebrew.brewfile" > "$state/Brewfile"
grep -q 'brew "maximlevey/tap/setapp-cli", trusted: true' "$state/Brewfile"
for formula in uv xcodegen zstd glslang; do
  grep -Fxq "brew \"$formula\", trusted: true" "$state/Brewfile" || { echo "Generated Brewfile missing $formula" >&2; exit 1; }
done
grep -q 'cask "refine"' "$state/Brewfile" || { echo 'Generated Brewfile missing Refine' >&2; exit 1; }
grep -q 'cask "orbstack"' "$state/Brewfile" || { echo 'Generated Brewfile missing OrbStack' >&2; exit 1; }
test "$(nix eval --no-update-lock-file --raw "path:$source_path#darwinConfigurations.$host.config.homebrew.prefix")" = /opt/homebrew
echo "Actual generated Brewfile and prefix verified"
# Verify lifecycle wiring without running a real activation.
cfg="path:$source_path#darwinConfigurations.$host.config"
# The user-facing Nix option is the only source of the Home Manager bundle.
nix eval --no-update-lock-file --json "$cfg.homebrew.setappApps" > "$state/setapp.json"
username=$(jq -er .username "$source_path/identity.json")
nix eval --no-update-lock-file --raw "$cfg.home-manager.users.$username.home.file.\".setapp/bundle\".text" > "$state/setapp-bundle"
jq -r '.[]' "$state/setapp.json" > "$state/setapp-expected"
cmp "$state/setapp-expected" "$state/setapp-bundle"
nix eval --no-update-lock-file --raw "$cfg.home-manager.users.$username.home.file.\".config/vscode/nix4vscode-extensions.json\".text" > "$state/vscode.json"
jq -e '(.extensions | length > 0) and (.extensions | map(.id) | unique | length) == (.extensions | length) and any(.extensions[]; .id == "ms-dotnettools.csdevkit")' "$state/vscode.json" >/dev/null
# Test the Firefox module against the actual pinned Betterfox ESR source,
# including negative cases without installing or evaluating another browser.
nix eval --no-update-lock-file --impure --json --expr '
  let
    f = builtins.getFlake (toString ./.);
    lib = f.inputs.nixpkgs.lib;
    compatible = version:
      let m = import ./home/modules/firefox.nix {
        firefox-darwin.overlay = _: _: { firefox-esr-bin = { inherit version; }; };
        betterfox = f.inputs.betterfox;
      } { inherit lib; pkgs = {}; config = {}; identity = {}; };
      in (builtins.head m.assertions).assertion;
    package = (f.inputs.firefox-darwin.overlay {} f.inputs.nixpkgs.legacyPackages.aarch64-darwin).firefox-esr-bin;
    major = lib.versions.major package.version;
  in {
    current = compatible package.version;
    patch = compatible "${major}.99.1esr";
    mismatched = compatible "0.0.1esr";
    notEsr = compatible "${major}.0.1";
  }' | jq -e '.current and .patch and (.mismatched | not) and (.notEsr | not)' >/dev/null
nix eval --no-update-lock-file --json "$cfg.home-manager.users.$username.targets.darwin.defaults.\"org.mozilla.firefox.plist\"" | jq -e '.DisableAppUpdate and .EnterprisePoliciesEnabled and (.ExtensionSettings["*"] == {"installation_mode":"blocked"}) and (.ExtensionSettings | del(.["*"]) | length == 12) and (.ExtensionSettings["uBlock0@raymondhill.net"].installation_mode == "force_installed") and (.ExtensionSettings["{d634138d-c276-4fc8-924b-40a0ea21d284}"].installation_mode == "force_installed") and (.DNSOverHTTPS == {"Enabled":false,"Locked":true}) and (.AIControls == {"Default":{"Value":"blocked","Locked":true},"Translations":{"Value":"available","Locked":true}}) and (.ExtensionSettings["nl-NL@dictionaries.addons.mozilla.org"].install_url == "https://addons.mozilla.org/firefox/downloads/latest/woordenboek-nederlands/latest.xpi") and (.PasswordManagerEnabled == false) and (.Preferences["spellchecker.dictionary"].Value == "nl,en-US") and (.Preferences["layout.spellcheckDefault"].Value == 1) and (.Preferences["browser.urlbar.suggest.recentsearches"] == {"Value":false,"Status":"locked"}) and (.Preferences["browser.urlbar.suggest.engines"] == {"Value":false,"Status":"locked"}) and (.RequestedLocales == ["nl","en-US"]) and (.DisplayBookmarksToolbar == "never") and (.AutofillAddressEnabled == false) and (.AutofillCreditCardEnabled == false) and (.Preferences["signon.firefoxRelay.feature"] == {"Value":"disabled","Status":"locked"}) and (.SearchEngines.Default == "Startpage.com") and (.SearchEngines.DefaultPrivate == "Startpage.com") and (.SearchEngines.Add[0].URLTemplate == "https://www.startpage.com/sp/search?query={searchTerms}") and (.SearchEngines.Remove | sort == (["Google","Bing","Perplexity","Wikipedia","Wikipedia (en)","Wikipedia (nl)","Startpage"] | sort)) and (.ExtensionSettings["langpack-nl@firefox.mozilla.org"].installation_mode == "normal_installed") and .DisableTelemetry and .DisableFirefoxStudies and (.SkipTermsOfUse == false) and (."3rdparty".Extensions | keys == ["uBlock0@raymondhill.net"]) and (."3rdparty".Extensions["uBlock0@raymondhill.net"] | keys == ["toOverwrite","userSettings"]) and (."3rdparty".Extensions["uBlock0@raymondhill.net"].userSettings == [["autoUpdate","true"],["cnameUncloakEnabled","true"],["hyperlinkAuditingDisabled","true"],["prefetchingDisabled","true"]]) and (."3rdparty".Extensions["uBlock0@raymondhill.net"].toOverwrite | keys == ["filterLists"]) and (."3rdparty".Extensions["uBlock0@raymondhill.net"].toOverwrite.filterLists | length == 14 and index("NLD-0") != null and index("curben-phishing") != null and index("adguard-spyware-url") != null and index("user-filters") != null)' >/dev/null
echo "Firefox ESR match, patch updates, mismatch rejection and policies verified"
bash tests/test-firefox-review.sh
nix eval --no-update-lock-file --json "$cfg" --apply 'c: {
  inherit (c.nix-homebrew) enable user autoMigrate enableRosetta mutableTaps;
  armPrefix = c.nix-homebrew.prefixes."/opt/homebrew".enable;
  intelPrefix = c.nix-homebrew.prefixes."/usr/local".enable;
  cleanup = c.homebrew.onActivation.cleanup;
  autoUpdate = c.homebrew.onActivation.autoUpdate;
  upgrade = c.homebrew.onActivation.upgrade;
  taps = builtins.attrNames c.nix-homebrew.taps;
  brewfileTaps = map (t: t.name) c.homebrew.taps;
}' | jq -e --arg user "$(jq -er .username "$source_path/identity.json")" \
  --argjson tapCount "$(jq -e '[.nodes[.root].inputs | keys[] | select(startswith("brew-tap-"))] | length' "$source_path/flake.lock")" '
  .enable and .autoMigrate and (.mutableTaps | not) and .armPrefix and
  (.enableRosetta | not) and (.intelPrefix | not) and
  (.user == $user) and (.cleanup == "none") and (.autoUpdate | not) and .upgrade and
  (.taps | length == $tapCount) and (.brewfileTaps | length == $tapCount) and
  (.taps | index("homebrew/homebrew-core") != null and index("homebrew/homebrew-cask") != null) and
  ((.taps | map(sub("/homebrew-"; "/")) | sort) == (.brewfileTaps | sort))' >/dev/null
nix eval --no-update-lock-file --raw "$cfg.system.activationScripts.homebrew.text" > "$state/homebrew-activation"
# The upstream module prepends its setup script before nix-darwin's bundle call.
setup=$(grep -n -m1 'setting up Homebrew prefixes' "$state/homebrew-activation" | cut -d: -f1)
bundle=$(grep -n -m1 'brew bundle' "$state/homebrew-activation" | cut -d: -f1)
test "$setup" -lt "$bundle"
prepare=$(grep -n -m1 "prepare-homebrew-taps" "$state/homebrew-activation" | cut -d: -f1)
test "$prepare" -lt "$setup"
if grep -Eq -- '--(zap|force-cleanup|cleanup)( |$)' "$state/homebrew-activation"; then echo 'Unexpected destructive native activation' >&2; exit 1; fi
grep -q HOMEBREW_NO_AUTOREMOVE "$state/homebrew-activation"
grep -q HOMEBREW_NO_INSTALL_CLEANUP "$state/homebrew-activation"
nix eval --no-update-lock-file --raw "$cfg.system.checks.text" > "$state/system-checks"
grep -q 'check-homebrew-prefix' "$state/system-checks"
grep -q 'prepare-homebrew-taps' "$state/system-checks"
grep -q 'INSTALLING_HOMEBREW=1' "$state/system-checks"
echo "Homebrew lifecycle, activation ordering and retained cleanup policy verified"

# Confirm every declared package actually exists in the exact pinned tap tree.
# The tap map includes the official core/cask sources, not live API metadata.
nix eval --option lazy-trees false --no-update-lock-file --json "$cfg" --apply 'c: {
  taps = builtins.mapAttrs (_: source: toString source) c.nix-homebrew.taps;
  casks = map (p: p.name) c.homebrew.casks;
  brews = map (p: p.name) c.homebrew.brews;
}' > "$state/tap-inventory.json"
python3 - "$state/tap-inventory.json" <<'PY_CHECK'
import json
from pathlib import Path
import sys

data = json.loads(Path(sys.argv[1]).read_text())
taps = {key.replace("/homebrew-", "/"): Path(value) for key, value in data["taps"].items()}
for entry_type, default_tap, directory in (("casks", "homebrew/cask", "Casks"), ("brews", "homebrew/core", "Formula")):
    by_tap = {}
    for entry in data[entry_type]:
        tap, sep, name = entry.rpartition("/")
        if not sep:
            tap, name = default_tap, entry
        if tap not in by_tap:
            by_tap[tap] = {p.stem for p in (taps[tap] / directory).rglob("*.rb")}
        assert name in by_tap[tap], f"Missing {entry_type} definition in pinned tap: {entry}"
print(f"Verified {len(data['casks'])} casks and {len(data['brews'])} formulae against {len(taps)} exact pinned taps")
PY_CHECK

# Real backup helper uses a temporary fixture; no real Homebrew is touched.
fixture="$state/tap-prefix"
mkdir -p "$fixture/Library/Taps/local/homebrew-custom" "$fixture/Cellar"
printf 'uncommitted local tap data\n' > "$fixture/Library/Taps/local/homebrew-custom/file"
bash nix/activation/prepare-homebrew-taps.sh preview "$fixture"
test -f "$fixture/Library/Taps/local/homebrew-custom/file"
test -z "$(find "$fixture/Library" -maxdepth 1 -name 'Taps.pre-nix-*' -print)"
bash nix/activation/prepare-homebrew-taps.sh migrate "$fixture"
test ! -e "$fixture/Library/Taps"
backup_file=$(find "$fixture/Library" -path '*/Taps/local/homebrew-custom/file' -print)
test "$(cat "$backup_file")" = "uncommitted local tap data"
test -d "$fixture/Cellar"
# Subsequent activation with an immutable tap link preserves the link and backup.
mkdir -p "$state/immutable-taps"
store_taps=$(nix store add-path "$state/immutable-taps")
ln -s "$store_taps" "$fixture/Library/Taps"
bash nix/activation/prepare-homebrew-taps.sh migrate "$fixture"
test "$(readlink "$fixture/Library/Taps")" = "$store_taps"
test -f "$backup_file"
# Non-Nix symlinks are refused, not followed or modified.
rm "$fixture/Library/Taps"
ln -s "$state" "$fixture/Library/Taps"
if bash nix/activation/prepare-homebrew-taps.sh preview "$fixture"; then echo 'External tap symlink unexpectedly accepted' >&2; exit 1; fi
test "$(readlink "$fixture/Library/Taps")" = "$state"
echo "Read-only tap preview, lossless migration backup and immutable link verified"


mkdir -p "$state/fixture" "$state/bin" "$state/brew/bin" "$state/repo"
jq --arg user "$(id -un)" '.profile = "personal" | .username = $user | .hostname = "test-host"' identity.json > "$state/fixture/identity.json"
python3 - "$state/fixture/identity.json" <<'PY_CANONICAL'
import json, sys
from pathlib import Path
p = Path(sys.argv[1])
p.write_text(json.dumps(json.loads(p.read_text()), ensure_ascii=False, indent=2, sort_keys=True) + "\n")
PY_CANONICAL
# Exercise an unversioned local file against a canonical schema 1 snapshot.
jq 'del(.schemaVersion)' "$state/fixture/identity.json" > "$state/personal.json"
chmod 600 "$state/personal.json"
export DOTFILES_PERSONAL_FILE="$state/personal.json"
mkdir -p "$state/fixture/scripts" "$state/fixture/nix/activation"
cp nix/activation/check-homebrew-prefix.sh nix/activation/prepare-homebrew-taps.sh "$state/fixture/nix/activation/"
# Stub only the application dispatch of the immutable manager. The real Go
# helper suites were run when building the package above.
cat > "$state/fixture/scripts/mock-setapp.py" <<'PY_FIXTURE'
import json
import os
import sys
with open(os.environ["MOCK_LOG"], "a") as log:
    print("setapp-" + sys.argv[1], file=log)
assert json.loads(sys.argv[2]) == ["Keep"]
if sys.argv[1] == "plan":
    print(json.dumps({"ready": True, "install": [], "remove":
        ["Extra"] if os.environ.get("MOCK_SETAPP_MODE") == "remove" else []}))
else:
    assert json.load(sys.stdin)["ready"]
PY_FIXTURE
cat > "$state/fixture/scripts/mock-vscode.py" <<'PY_FIXTURE'
import json
import os
import sys
with open(os.environ["MOCK_LOG"], "a") as log:
    print("vscode-" + sys.argv[1], file=log)
assert json.loads(sys.argv[2]) == {"extensions": [], "editorVersion": "1.151.1"}
if sys.argv[1] == "plan":
    print(json.dumps({"installed": {}, "install": [], "remove":
        ["test.extra"] if os.environ.get("MOCK_VSCODE_MODE") == "remove" else []}))
else:
    assert "installed" in json.load(sys.stdin)
PY_FIXTURE
printf 'a\n' > "$state/fixture/flake.lock"
first=$(nix store add-path "$state/fixture")
printf 'b\n' > "$state/fixture/flake.lock"
second=$(nix store add-path "$state/fixture")
export MOCK_FIRST="$first" MOCK_SOURCE="$first" MOCK_BREW="$state/brew" MOCK_LOG="$state/log" MOCK_MANAGER="$script"
export MOCK_BREW_MODE=removals
# Fake an already managed prefix; no real installation is touched.
touch "$state/brew/.managed_by_nix_darwin"
mkdir -p "$state/brew/Library" "$state/brew-code"
ln -s "$state/brew-code" "$state/brew/Library/Homebrew"
cat > "$state/bin/nix" <<'EOF'
#!/usr/bin/env bash
set -eu
case "$1" in
  store) printf '%s\n' "$MOCK_SOURCE" ;;
  flake) printf '{"path":"%s"}\n' "$MOCK_SOURCE" ;;
  eval)
    case "$*" in
      *homebrew.brewfile) echo 'cask "keepme"' ;;
      *homebrew.onActivation.cleanup) printf none ;;
      *homebrew.prefix) printf '%s' "$MOCK_BREW" ;;
      *nix4vscode-extensions.json*)
        [[ "$*" == *"path:$MOCK_SOURCE"* ]]
        printf '{"extensions":[],"editorVersion":"1.151.1"}' ;;
      *homebrew.setappApps)
        [[ "$*" == *"path:$MOCK_SOURCE"* ]]
        printf '["Keep"]' ;;
      *) exit 20 ;;
    esac ;;
  run)
    case " $* " in
      *" _validate-personal "*)
        [[ "$*" == *".#dotfiles"* ]]
        shift
        while [[ "$1" != -- ]]; do shift; done
        shift
        echo "validate-personal" >> "$MOCK_LOG"
        exec "$MOCK_MANAGER" "$@" ;;
      *" _setapp "*|*" _vscode "*)
        [[ "$*" == *"path:$MOCK_SOURCE#dotfiles"* ]]
        shift
        while [[ "$1" != -- ]]; do shift; done
        shift
        case "$1" in
          _setapp) helper=mock-setapp.py ;;
          _vscode) helper=mock-vscode.py ;;
          *) exit 22 ;;
        esac
        shift
        exec python3 "$MOCK_SOURCE/scripts/$helper" "$@" ;;
      *) echo "nh $*" >> "$MOCK_LOG"
        if [[ " $* " != *" --dry "* && ! -e "$MOCK_BREW" ]]; then
          mkdir -p "$MOCK_BREW/bin" "$MOCK_BREW/Library"
          cp "$(dirname "$MOCK_LOG")/brew/bin/brew" "$MOCK_BREW/bin/brew"
          touch "$MOCK_BREW/.managed_by_nix_darwin"
          ln -s "$(dirname "$MOCK_LOG")/brew-code" "$MOCK_BREW/Library/Homebrew"
        fi
        if [[ " $* " != *" --dry "* && -n "${MOCK_POST_BREW_MODE:-}" ]]; then
          echo "$MOCK_POST_BREW_MODE" > "$MOCK_LOG.after-switch"
        fi ;;
    esac ;;
  *) exit 21 ;;
esac
EOF
cat > "$state/bin/just" <<'EOF'
#!/usr/bin/env bash
echo "just $*" >> "$MOCK_LOG"
EOF
cat > "$state/bin/uname" <<'EOF'
#!/usr/bin/env bash
echo Darwin
EOF
cat > "$state/brew/bin/brew" <<'EOF'
#!/usr/bin/env bash
set -eu
[[ "$1" == bundle && "$3" == --file=* ]]
[[ "$(cat "${3#--file=}")" == 'cask "keepme"' ]]
[[ "$HOMEBREW_NO_AUTOREMOVE" == 1 && "$HOMEBREW_NO_INSTALL_CLEANUP" == 1 ]]
if [[ "$2" == check ]]; then
  [[ "$4" == --no-upgrade && "$#" == 4 ]]
  echo brew-check >> "$MOCK_LOG"
  exit 0
fi
[[ "$2" == cleanup && "$4" == --formula && "$5" == --cask && "$6" == --tap && "$7" == --mas ]]
if [[ "$#" == 9 ]]; then
  [[ "$8" == --force && "$9" == --zap ]]
  echo brew-cleanup >> "$MOCK_LOG"
  exit 0
fi
[[ "$#" == 7 ]]
[[ ! -t 0 && ! -t 1 ]]
# Reading must produce EOF, not input permitting a destructive confirmation.
if read -r answer; then exit 90; fi
echo 'brew-preview' >> "$MOCK_LOG"
mode="$MOCK_BREW_MODE"
if [[ -f "$MOCK_LOG.after-switch" ]]; then mode=$(cat "$MOCK_LOG.after-switch"); fi
case "$mode" in
  drift)
    printf 'Would uninstall casks:\nremove-me\nnew-app\nRun \x60brew bundle cleanup --force\x60 to make these changes.\n'
    exit 1 ;;
  removals)
    printf 'Would uninstall casks:\nremove-me\nRun \x60brew bundle cleanup --force\x60 with the same options to make these changes.\n'
    exit 1 ;;
  removals_pinned)
    printf 'Would uninstall casks:\nremove-me\nRun \x60brew bundle cleanup --force\x60 to make these changes.\n'
    exit 1 ;;
  failed) echo 'Error: invalid Brewfile'; exit 1 ;;
  failed_with_marker)
    printf 'Would uninstall casks:\nremove-me\nRun \x60brew bundle cleanup --force\x60 with the same options to make these changes.\nError: cleanup failed\n'
    exit 1 ;;
  *) exit 0 ;;
esac
EOF
cat > "$state/bin/scutil" <<'EOF'
#!/usr/bin/env bash
echo test-host
EOF
chmod +x "$state/bin/"* "$state/brew/bin/brew"
export PATH="$state/bin:$PATH"
# The real Go entry point validates the checkout root and uses its bootstrap
# helper to materialize the fake source; provide only public fixture files.
mkdir -p "$state/repo/scripts"
cp "$repo/scripts/personal-source.sh" "$state/repo/scripts/"
cp "$repo"/{flake.nix,justfile,identity.json} "$state/repo/"
cd "$state/repo"
git init -q
# Refuse tracked private files (and a hardlinked alias outside the checkout)
# before even invoking the Nix-built validator, which snapshots the public tree.
cp "$state/personal.json" "$state/repo/tracked-personal.json"
chmod 600 "$state/repo/tracked-personal.json"
git add tracked-personal.json
ln "$state/repo/tracked-personal.json" "$state/hardlinked.json"
if DOTFILES_PERSONAL_FILE="$state/repo/tracked-personal.json" "$script" diff; then echo 'Tracked personal file accepted' >&2; exit 1; fi
if DOTFILES_PERSONAL_FILE="$state/hardlinked.json" "$script" diff; then echo 'Hardlinked tracked personal file accepted' >&2; exit 1; fi
if [[ -f "$MOCK_LOG" ]] && grep -q '^validate-personal' "$MOCK_LOG"; then echo 'Nix validation ran before private path guard' >&2; exit 1; fi
rm "$state/hardlinked.json"
git rm -f tracked-personal.json
# Missing/fixture personal data must not invoke even the mocked activation.
if DOTFILES_PERSONAL_FILE="$state/missing.json" "$script" diff; then echo 'Missing personal configuration accepted' >&2; exit 1; fi
cp "$state/personal.json" "$state/fixture-invalid.json"
chmod 600 "$state/fixture-invalid.json"
jq '.profile = "example"' "$state/personal.json" > "$state/fixture-invalid.json"
if DOTFILES_PERSONAL_FILE="$state/fixture-invalid.json" "$script" diff; then echo 'Public fixture accepted' >&2; exit 1; fi
# An unsupported schema must fail before invoking even a mocked preview.
jq '.schemaVersion = 2' "$state/personal.json" > "$state/fixture-invalid.json"
if DOTFILES_PERSONAL_FILE="$state/fixture-invalid.json" "$script" diff; then echo 'Unsupported schema accepted' >&2; exit 1; fi
# Dry-run captures planned removals without force or prompt.
"$script" diff
test "$(cat .git/dotfiles-preview)" = "$first"
grep -q -- '--dry' "$MOCK_LOG"
grep -q -- '--no-update-lock-file' "$MOCK_LOG"
# Same source can activate only with explicit unattended consent.
if "$script" switch </dev/null; then echo 'Unconfirmed switch unexpectedly succeeded' >&2; exit 1; fi
# A change after preview aborts before any activation or sync.
export MOCK_SOURCE="$second"
if DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null; then echo 'Changed source unexpectedly activated' >&2; exit 1; fi
test "$(grep -c '^nh ' "$MOCK_LOG")" = 1
export MOCK_SOURCE="$first"
DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null
test ! -f .git/dotfiles-preview
test "$(grep -c '^nh ' "$MOCK_LOG")" = 2
test "$(grep -cF "path:$first" "$MOCK_LOG")" = 2
if grep -q '^just sync' "$MOCK_LOG"; then echo 'Previewed source re-synced unexpectedly' >&2; exit 1; fi
# Setapp apply occurs only after successful nh activation; unattended removal
# requires its own explicit permission, not the existing Brew-only switch flag.
export MOCK_SETAPP_MODE=remove
"$script" diff
before_apply=$(grep -c '^setapp-apply' "$MOCK_LOG")
if DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null; then
  echo 'Unconfirmed Setapp removal unexpectedly accepted' >&2
  exit 1
fi
test "$(grep -c '^setapp-apply' "$MOCK_LOG")" = "$before_apply"
DOTFILES_CONFIRM_ZAP=1 DOTFILES_CONFIRM_SETAPP_CLEANUP=1 "$script" switch </dev/null
test "$(tail -1 "$MOCK_LOG")" = vscode-apply
test "$(tail -2 "$MOCK_LOG" | head -1)" = setapp-apply
test "$(tail -3 "$MOCK_LOG" | head -1)" = brew-cleanup
export MOCK_SETAPP_MODE=clean
export MOCK_VSCODE_MODE=remove
"$script" diff
before_apply=$(grep -c '^vscode-apply' "$MOCK_LOG")
if DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null; then
  echo 'Unconfirmed VS Code removal unexpectedly accepted' >&2
  exit 1
fi
test "$(grep -c '^vscode-apply' "$MOCK_LOG")" = "$before_apply"
DOTFILES_CONFIRM_ZAP=1 DOTFILES_CONFIRM_VSCODE_CLEANUP=1 "$script" switch </dev/null
test "$(tail -1 "$MOCK_LOG")" = vscode-apply
export MOCK_VSCODE_MODE=clean
# Actual preview errors fail closed, and no stale preview is kept.
export MOCK_BREW_MODE=failed
if "$script" diff; then echo 'Failed cleanup unexpectedly accepted' >&2; exit 1; fi
test ! -f .git/dotfiles-preview
# A marker alone must not disguise a real reported error.
export MOCK_BREW_MODE=failed_with_marker
if "$script" diff; then echo 'Error plus marker unexpectedly accepted' >&2; exit 1; fi
test ! -f .git/dotfiles-preview
# With no preview, switch syncs exactly once and only activates its snapshot.
export MOCK_BREW_MODE=clean
DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null
test "$(grep -c '^just sync' "$MOCK_LOG")" = 1
test ! -f .git/dotfiles-preview
# The pinned Brew 7.0.15 marker omits "with the same options".
export MOCK_BREW_MODE=removals_pinned
"$script" diff
test "$(cat .git/dotfiles-preview)" = "$first"
rm -f .git/dotfiles-preview

# Post-install inventory drift aborts before any unapproved zap.
export MOCK_BREW_MODE=removals
"$script" diff
before_cleanup=$(grep -c '^brew-cleanup' "$MOCK_LOG")
export MOCK_POST_BREW_MODE=drift
if DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null; then echo 'Post-install drift unexpectedly accepted' >&2; exit 1; fi
test "$(grep -c '^brew-cleanup' "$MOCK_LOG")" = "$before_cleanup"
test -f .git/dotfiles-preview
unset MOCK_POST_BREW_MODE
rm -f "$MOCK_LOG.after-switch" .git/dotfiles-preview

# A fresh machine has no brew to invoke. It previews and switches via nh,
# while the real nix-homebrew module would install Brew during activation.
before_brew=$(grep -c '^brew-preview' "$MOCK_LOG")
export MOCK_BREW="$state/fresh-prefix" MOCK_BREW_MODE=clean
"$script" diff
test "$(cat .git/dotfiles-preview)" = "$first"
DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null
test "$(grep -c '^brew-preview' "$MOCK_LOG")" = "$((before_brew + 1))"
test -e "$MOCK_BREW/.managed_by_nix_darwin"

# A partial prefix is not a fresh installation; fail closed.
mkdir -p "$state/partial-prefix/Cellar"
export MOCK_BREW="$state/partial-prefix"
if "$script" diff; then echo 'Partial prefix unexpectedly accepted' >&2; exit 1; fi
test ! -f .git/dotfiles-preview

# An official existing checkout can be adopted; tracked edits cannot.
export MOCK_BREW="$state/legacy-prefix"
mkdir -p "$MOCK_BREW/bin" "$MOCK_BREW/Library/Homebrew" "$MOCK_BREW/Cellar"
cp "$state/brew/bin/brew" "$MOCK_BREW/bin/brew"
printf '# Homebrew\n' > "$MOCK_BREW/README.md"
git -C "$MOCK_BREW" init -q
git -C "$MOCK_BREW" remote add origin https://github.com/Homebrew/brew.git
git -C "$MOCK_BREW" add README.md bin/brew
git -C "$MOCK_BREW" -c user.email=ci@invalid.tld -c user.name=CI commit -qm fixture
"$script" diff
test "$(cat .git/dotfiles-preview)" = "$first"
printf 'local change\n' >> "$MOCK_BREW/README.md"
if DOTFILES_CONFIRM_ZAP=1 "$script" switch </dev/null; then echo 'Modified legacy prefix unexpectedly accepted' >&2; exit 1; fi
test -d "$MOCK_BREW/Cellar"
echo "Exact preview, fresh install, safe adoption and non-destructive Brew tests passed"
