#!/usr/bin/env bash
# Verify the official signed bundle and generated profile; no activation.
set -euo pipefail
generation=${1:?generation path required}
manager=${2:-}
if [[ -z "$manager" ]]; then
  manager_path=$(nix build --no-update-lock-file --no-link --print-out-paths .#dotfiles)
  manager="$manager_path/bin/dotfiles"
fi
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
# Inspect the actual plist Home Manager imports, not the live user's defaults.
policies=$(grep -oE '/nix/store/[a-z0-9]+-org\.mozilla\.firefox\.plist\.plist' "$generation/activate" | sort -u)
/usr/bin/plutil -lint "$policies"
for key in DisableAccounts DisableTelemetry DisableFirefoxStudies UserMessaging:SkipOnboarding; do
  test "$(/usr/libexec/PlistBuddy -c "Print :$key" "$policies")" = true
done
for pref in browser.crashReports.unsubmittedCheck.autoSubmit2 browser.crashReports.unsubmittedCheck.enabled browser.tabs.crashReporting.sendReport browser.urlbar.suggest.recentsearches browser.urlbar.suggest.engines; do
  test "$(/usr/libexec/PlistBuddy -c "Print :Preferences:$pref:Value" "$policies")" = false
  test "$(/usr/libexec/PlistBuddy -c "Print :Preferences:$pref:Status" "$policies")" = locked
done
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:signon.firefoxRelay.feature:Value' "$policies")" = disabled
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:signon.firefoxRelay.feature:Status' "$policies")" = locked
test "$(/usr/libexec/PlistBuddy -c 'Print :DisplayBookmarksToolbar' "$policies")" = never
for key in AutofillAddressEnabled AutofillCreditCardEnabled PasswordManagerEnabled; do
  test "$(/usr/libexec/PlistBuddy -c "Print :$key" "$policies")" = false
done
test -z "$(/usr/libexec/PlistBuddy -c 'Print :OverrideFirstRunPage' "$policies")"
case "$(/usr/libexec/PlistBuddy -c 'Print :SkipTermsOfUse' "$policies")" in
  true|false) ;;
  *) exit 1 ;;
esac
# Check the portable layout and official new-tab sections in the generated plist.
 /usr/bin/plutil -convert json -o - "$policies" | jq -e '
  .FirefoxHome == {
    Search:true, TopSites:false, SponsoredTopSites:false, Highlights:false,
    Stories:false, SponsoredStories:false, Weather:false, Widgets:{Enabled:false}, Locked:true
  } and
  .Preferences["browser.uiCustomization.state"].Status == "user" and
  (.Preferences["browser.uiCustomization.state"].Value | fromjson |
    .currentVersion == 24 and
    (.placements["nav-bar"] | length == (unique | length)) and
    (.placements["nav-bar"] | all(.[]; startswith("customizableui-special-spring") | not)) and
    (.placements["nav-bar"] | .[-4:] == [
      "unified-extensions-button",
      "_d634138d-c276-4fc8-924b-40a0ea21d284_-browser-action",
      "ublock0_raymondhill_net-browser-action",
      "_116f2aed-395e-42cd-8bf1-1b221519911d_-browser-action"
    ])) and
  ([.ExtensionSettings | to_entries[] | select(.value.default_area == "navbar") | .key] | sort) ==
    (["{d634138d-c276-4fc8-924b-40a0ea21d284}","uBlock0@raymondhill.net",
      "{116f2aed-395e-42cd-8bf1-1b221519911d}"] | sort) and
  ([.ExtensionSettings | to_entries[] | select(.value.default_area == "menupanel") | .key] | sort) ==
    (["ATBC@EasonWong", "sponsorBlocker@ajay.app", "gdpr@cavi.au.dk",
      "deArrow@ajay.app", "browser-companion@refine.sh",
      "{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad}",
      "jid1-tfBgelm3d4bLkQ@jetpack"] | sort)
' >/dev/null
# Catch incompatible CustomizableUI state schema updates before applying a layout.
cui_version=$(/usr/bin/unzip -p "$app/Contents/Resources/omni.ja" moz-src/browser/components/customizableui/CustomizableUI.sys.mjs 2>/dev/null || true)
grep -Eq '^var kVersion = 24;' <<<"$cui_version"
# Only the declared add-ons can be installed. Keep the local translation
# exception explicit so Betterfox's AI default does not disable other languages.
 /usr/bin/plutil -convert json -o - "$policies" | jq -e '
  .DNSOverHTTPS == {Enabled:false,Locked:true} and
  .AIControls == {Default:{Value:"blocked",Locked:true},Translations:{Value:"available",Locked:true}} and
  .ExtensionSettings["*"] == {installation_mode:"blocked"} and
  ([.ExtensionSettings | to_entries[] | select(.value.installation_mode == "force_installed") | .key] | sort) ==
    (["{d634138d-c276-4fc8-924b-40a0ea21d284}","uBlock0@raymondhill.net"] | sort)
' >/dev/null
# All declared extensions use their stable AMO IDs and official signed update URLs.
while read -r id slug; do
  mode=normal_installed
  case "$id" in
    uBlock0@raymondhill.net|'{d634138d-c276-4fc8-924b-40a0ea21d284}') mode=force_installed ;;
  esac
  test "$(/usr/libexec/PlistBuddy -c "Print :ExtensionSettings:$id:installation_mode" "$policies")" = "$mode"
  test "$(/usr/libexec/PlistBuddy -c "Print :ExtensionSettings:$id:install_url" "$policies")" = "https://addons.mozilla.org/firefox/downloads/latest/$slug/latest.xpi"
done <<'EXTENSIONS'
uBlock0@raymondhill.net ublock-origin
{d634138d-c276-4fc8-924b-40a0ea21d284} 1password-x-password-manager
ATBC@EasonWong adaptive-tab-bar-colour
sponsorBlocker@ajay.app sponsorblock
gdpr@cavi.au.dk consent-o-matic
deArrow@ajay.app dearrow
browser-companion@refine.sh refine-grammar-checker
{116f2aed-395e-42cd-8bf1-1b221519911d} free-game-claime-steam-epic
nl-NL@dictionaries.addons.mozilla.org woordenboek-nederlands
{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad} refined-github-
jid1-tfBgelm3d4bLkQ@jetpack copy-as-markdown
EXTENSIONS
# Validate every declared AMO XPI and its actual release hash, identity,
# compatibility and signing metadata without installing it. Firefox itself
# enforces the cryptographic signature when the add-on is installed.
"$manager" _firefox-addons "$version" "$policies"
# Mozilla's optimized omni.ja ZIP produces an unzip warning; verify the
# bundled English dictionary entries independently of the Dutch add-on.
archive_entries=$(/usr/bin/unzip -Z1 "$app/Contents/Resources/omni.ja" 2>/dev/null || true)
grep -Fxq 'dictionaries/en-US.aff' <<<"$archive_entries"
grep -Fxq 'dictionaries/en-US.dic' <<<"$archive_entries"
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:spellchecker.dictionary:Value' "$policies")" = nl,en-US
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:layout.spellcheckDefault:Value' "$policies")" = 1
# Firefox treats explicit content languages as understood and never offers
# automatic translation for either entry in the locked exclusion list.
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:intl.accept_languages:Value' "$policies")" = nl,en-US,en
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:intl.accept_languages:Status' "$policies")" = user
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:browser.translations.neverTranslateLanguages:Value' "$policies")" = nl,en
test "$(/usr/libexec/PlistBuddy -c 'Print :Preferences:browser.translations.neverTranslateLanguages:Status' "$policies")" = locked
# Home Manager obtains the Dutch language pack for the exact ESR build.
test "$(/usr/libexec/PlistBuddy -c 'Print :RequestedLocales:0' "$policies")" = nl
test "$(/usr/libexec/PlistBuddy -c 'Print :RequestedLocales:1' "$policies")" = en-US
test "$(/usr/libexec/PlistBuddy -c 'Print :ExtensionSettings:langpack-nl@firefox.mozilla.org:installation_mode' "$policies")" = normal_installed
test "$(/usr/libexec/PlistBuddy -c 'Print :ExtensionSettings:langpack-nl@firefox.mozilla.org:install_url' "$policies")" = "https://releases.mozilla.org/pub/firefox/releases/$version/linux-x86_64/xpi/nl.xpi"
# Preserve other user search engines; only hide the requested built-ins and
# the redundant regional Startpage entry.
 /usr/bin/plutil -convert json -o - "$policies" | jq -e '
  .SearchEngines |
    .Default == "Startpage.com" and .DefaultPrivate == "Startpage.com" and
    .Add == [{"Name":"Startpage.com","URLTemplate":"https://www.startpage.com/sp/search?query={searchTerms}","Method":"GET","Alias":"@sp"}] and
    (.Remove | sort) == (["Google","Bing","Perplexity","Wikipedia","Wikipedia (en)","Wikipedia (nl)","Startpage"] | sort)
' >/dev/null
# Only public filter subscriptions and selected privacy defaults are managed.
# Parse the generated plist to verify the exact managed keys and string pairs.
/usr/bin/plutil -convert json -o - "$policies" | jq -e '
  (."3rdparty".Extensions | keys == ["uBlock0@raymondhill.net"]) and
  (."3rdparty".Extensions["uBlock0@raymondhill.net"] | keys == ["toOverwrite","userSettings"]) and
  (."3rdparty".Extensions["uBlock0@raymondhill.net"].userSettings == [["autoUpdate","true"],["cnameUncloakEnabled","true"],["hyperlinkAuditingDisabled","true"],["prefetchingDisabled","true"]]) and
  (."3rdparty".Extensions["uBlock0@raymondhill.net"].toOverwrite | keys == ["filterLists"]) and
  (."3rdparty".Extensions["uBlock0@raymondhill.net"].toOverwrite.filterLists |
    length == 14 and all(.[]; type == "string") and
    index("user-filters") != null and index("NLD-0") != null and
    index("curben-phishing") != null and index("adguard-spyware-url") != null)
' >/dev/null
# Verify actual Home Manager activation order, without executing activation.
check_line=$(grep -n -m1 'Activating.*"checkFirefoxProfile"' "$generation/activate" | cut -d: -f1)
collision_line=$(grep -n -m1 'Activating.*"checkLinkTargets"' "$generation/activate" | cut -d: -f1)
link_line=$(grep -n -m1 'Activating.*"linkGeneration"' "$generation/activate" | cut -d: -f1)
finish_line=$(grep -n -m1 'Activating.*"finishFirefoxMigration"' "$generation/activate" | cut -d: -f1)
test "$check_line" -lt "$collision_line"
test "$collision_line" -lt "$link_line"
test "$link_line" -lt "$finish_line"
echo "Signed Firefox ESR $version, matching Betterfox profile and migration ordering OK"
