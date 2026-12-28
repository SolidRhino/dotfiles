#!/usr/bin/env bash
set -euo pipefail
repo=$(pwd)
state=$(mktemp -d)
trap 'rm -rf "$state"' EXIT
home="$state/home"
profile="$home/Library/Application Support/Firefox"
marker="$home/.config/dotfiles/firefox-profile-migration-approved"
check() { bash "$repo/nix/activation/check-firefox-profile.sh" "$home" "${1:-}"; }
mkdir -p "$profile/Profiles/default" "${marker%/*}"
check # Fresh install.
printf 'unmanaged user preference\n' > "$profile/Profiles/default/user.js"
if check; then echo 'Unmanaged user.js unexpectedly accepted' >&2; exit 1; fi
rm "$profile/Profiles/default/user.js"
printf 'unmanaged registry\n' > "$profile/profiles.ini"
printf 'unmanaged user preference\n' > "$profile/Profiles/default/user.js"
# A generated diagnostic manifest is deliberately NOT migration approval.
touch "${marker%/*}/firefox.json"
if check; then echo 'Unmanaged profile unexpectedly accepted' >&2; exit 1; fi
ln -s "${marker%/*}/firefox.json" "$marker"
if check; then echo 'Symlink marker unexpectedly accepted' >&2; exit 1; fi
rm "$marker"
touch "$marker"
check
[[ $(cat "$profile/profiles.ini") == 'unmanaged registry' ]]
[[ $(cat "$profile/Profiles/default/user.js") == 'unmanaged user preference' ]]
rm "$marker" "$profile/profiles.ini" "$profile/Profiles/default/user.js"
old="$state/previous/home-files/Library/Application Support/Firefox"
mkdir -p "$old/Profiles/default"
old=$(cd "$old" && pwd -P)
touch "$old/profiles.ini" "$old/Profiles/default/user.js"
ln -s "$old/profiles.ini" "$profile/profiles.ini"
ln -s "$old/Profiles/default/user.js" "$profile/Profiles/default/user.js"
check "$state/previous"
if check; then echo 'A foreign profile symlink unexpectedly accepted' >&2; exit 1; fi
echo 'Firefox fresh install, explicit migration approval and previous-generation links verified'

# Exercise the real read-only doctor entry point with malformed identity through
# a fixture: it must report errors and reach later sections without Nix eval.
fixture="$state/doctor"
mkdir -p "$fixture/scripts" "$fixture/nix/activation" "$fixture/bin" "$fixture/source" "$fixture/home"
cp "$repo/scripts/doctor.sh" "$fixture/scripts/"
printf '{malformed' > "$fixture/source/identity.json"
cat > "$fixture/scripts/personal-source.sh" <<'STUB'
printf '%s\n' "$DOCTOR_SOURCE"
STUB
printf 'echo fresh\n' > "$fixture/nix/activation/check-homebrew-prefix.sh"
printf 'exit 0\n' > "$fixture/nix/activation/prepare-homebrew-taps.sh"
cat > "$fixture/bin/nix" <<'STUB'
#!/usr/bin/env bash
if [[ "$1" == --version ]]; then echo 'nix test'; else echo 'unexpected Nix eval' >> "$DOCTOR_EVALS"; exit 1; fi
STUB
printf '#!/usr/bin/env bash\necho Darwin\n' > "$fixture/bin/uname"
chmod +x "$fixture/bin/nix" "$fixture/bin/uname"
cd "$fixture"
if HOME="$fixture/home" XDG_CONFIG_HOME="$fixture/home/.config" DOCTOR_SOURCE="$fixture/source" DOCTOR_EVALS="$fixture/evals" PATH="$fixture/bin:$PATH" bash scripts/doctor.sh > "$fixture/output" 2>&1; then
  echo 'Doctor incorrectly accepted malformed identity' >&2; exit 1
fi
grep -q 'FAIL  Configured hostname or username unavailable' "$fixture/output"
grep -q 'FAIL  VS Code doctor preview unavailable' "$fixture/output"
grep -q 'FAIL  Firefox ESR and Betterfox compatibility check failed' "$fixture/output"
grep -q 'WARN  mise config absent' "$fixture/output"
test ! -e "$fixture/evals"
if grep -qi 'parse error' "$fixture/output"; then cat "$fixture/output"; exit 1; fi
echo 'Doctor reports malformed identity and completes remaining checks'
