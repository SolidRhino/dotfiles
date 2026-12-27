#!/usr/bin/env bash
# Verify the official signed bundle and generated profile; no activation.
set -euo pipefail
generation=${1:?generation path required}
app="$generation/home-path/Applications/Firefox.app"
manifest="$generation/home-files/.config/dotfiles/firefox.json"
user_js="$generation/home-files/Library/Application Support/Firefox/Profiles/default/user.js"
version=$(jq -er .version "$manifest")
major=$(jq -er '.esrMajor | select(test("^[0-9]+$"))' "$manifest")
test "$(jq -er .betterfoxMajor "$manifest")" = "$major"
test "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$app/Contents/Info.plist")" = "${version%esr}"
/usr/bin/codesign --verify --deep --strict -R='anchor apple generic and certificate leaf[subject.OU] = "43AQ936H96"' "$app"
grep -Eq "version: $major(\.[0-9]+)? ESR" "$user_js"
grep -q 'Default=1' "$generation/home-files/Library/Application Support/Firefox/profiles.ini"
# The signed app is unwrapped, so both terminal and GUI launches must use
# the legacy profile selector to avoid writes to the immutable registry.
agent="$generation/LaunchAgents/org.nix-community.home.firefox-profile-env.plist"
/usr/bin/plutil -lint "$agent"
test "$(/usr/libexec/PlistBuddy -c 'Print :RunAtLoad' "$agent")" = true
/usr/libexec/PlistBuddy -c 'Print :ProgramArguments' "$agent" | grep -q 'launchctl.*setenv.*MOZ_LEGACY_PROFILES.*1'
grep -q 'MOZ_LEGACY_PROFILES="1"' "$generation/home-path/etc/profile.d/hm-session-vars.sh"
# Verify actual Home Manager activation order, without executing activation.
check_line=$(grep -n -m1 'Activating.*"checkFirefoxProfile"' "$generation/activate" | cut -d: -f1)
collision_line=$(grep -n -m1 'Activating.*"checkLinkTargets"' "$generation/activate" | cut -d: -f1)
link_line=$(grep -n -m1 'Activating.*"linkGeneration"' "$generation/activate" | cut -d: -f1)
finish_line=$(grep -n -m1 'Activating.*"finishFirefoxMigration"' "$generation/activate" | cut -d: -f1)
test "$check_line" -lt "$collision_line"
test "$collision_line" -lt "$link_line"
test "$link_line" -lt "$finish_line"
echo "Signed Firefox ESR $version, matching Betterfox profile and migration ordering OK"
