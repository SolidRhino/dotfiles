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
echo "Signed Firefox ESR $version and matching generated Betterfox profile OK"
