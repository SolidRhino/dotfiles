#!/usr/bin/env bash
# Read-only diagnostics; never list credentials or invoke SSH authentication.
set -euo pipefail
failures=0
interactive=false
color=false
if [[ -t 1 && "${TERM:-}" != dumb && -z "${CI:-}" ]]; then
  interactive=true
  [[ "${NO_COLOR+x}" == x ]] || color=true
fi
status() {
  local level=$1 ansi=$2
  shift 2
  if $color; then printf '\033[%sm%-5s\033[0m %s\n' "$ansi" "$level" "$*"
  else printf '%-5s %s\n' "$level" "$*"; fi
}
section() {
  if $interactive; then
    printf '\n'
    if $color; then printf '\033[1;95m%s\033[0m\n' "$*"
    else printf '%s\n' "$*"; fi
  fi
}
ok() { status OK '1;92' "$*"; }
warn() { status WARN '1;93' "$*"; }
bad() { status FAIL '1;91' "$*"; failures=$((failures+1)); }
section "SYSTEM DIAGNOSTICS"
for tool in nix git jq just; do
  if command -v "$tool" >/dev/null; then ok "$tool present"; else bad "$tool missing"; fi
done
if command -v nix >/dev/null && nix --version >/dev/null; then ok "Nix executable"; else bad "Nix unavailable"; fi
if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  ok "Git checkout"
  if [[ -n "$(git --no-optional-locks status --porcelain --untracked-files=no)" ]]; then warn "Tracked files changed; review before switching"; fi
fi
source_path=$(bash "$(dirname "$0")/personal-source.sh") || exit 1
ref="path:$source_path"
identity="$source_path/identity.json"
# Guard each lookup: an assignment outside an if would abort under set -e.
configured_host= configured_user=
if command -v jq >/dev/null &&
  configured_host=$(jq -er '.hostname | strings | select(length > 0)' "$identity" 2>/dev/null) &&
  configured_user=$(jq -er '.username | strings | select(length > 0)' "$identity" 2>/dev/null); then
  :
else
  bad "Configured hostname or username unavailable"
  configured_host= configured_user=
fi
if [[ "$(uname -s)" == Darwin ]]; then
  # Build only the manager from the exact selected source. On a broken flake,
  # keep doctor useful: report missing diagnostics rather than aborting.
  manager_bin=
  if [[ -n "$configured_host" && -n "$configured_user" ]] &&
    manager_path=$(nix build --no-update-lock-file --no-write-lock-file --no-link --print-out-paths "$ref#dotfiles" 2>/dev/null) &&
    [[ "$manager_path" == /nix/store/* && -x "$manager_path/bin/dotfiles" ]]; then
    manager_bin="$manager_path/bin/dotfiles"
  elif [[ -n "$configured_host" && -n "$configured_user" ]]; then
    warn "Packaged dotfiles manager unavailable; app diagnostics may be incomplete"
  fi
  section "HOMEBREW & SETAPP"
  if layout=$(bash nix/activation/check-homebrew-prefix.sh /opt/homebrew); then
    case "$layout" in
      fresh) ok "Homebrew not installed; nix-homebrew will install on switch" ;;
      managed) ok "Nix-managed Homebrew present" ;;
      existing) ok "Official Homebrew ready for adoption" ;;
    esac
  else bad "Homebrew prefix needs manual review before activation"; fi
  if ! bash nix/activation/prepare-homebrew-taps.sh preview /opt/homebrew; then bad "Homebrew taps need manual review"; fi
  if [[ -n "$configured_host" && -n "$configured_user" ]] && [[ -n "$manager_bin" ]] &&
    setapp_apps=$(nix eval --no-update-lock-file --no-write-lock-file --json "$ref#darwinConfigurations.$configured_host.config.homebrew.setappApps") &&
    setapp_plan=$("$manager_bin" _setapp plan "$setapp_apps" --user "$configured_user"); then
    if jq -e '.ready' <<<"$setapp_plan" >/dev/null; then
      ok "Setapp present; $(jq -r '.install | length' <<<"$setapp_plan") installs, $(jq -r '.remove | length' <<<"$setapp_plan") removals pending"
      if [[ ! -x /opt/homebrew/bin/setapp-cli ]]; then warn "Setapp CLI will be installed on switch"; fi
    else warn "Setapp: $(jq -r .reason <<<"$setapp_plan")"; fi
  else bad "Setapp preview unavailable"; fi
  section "VISUAL STUDIO CODE"
  home_cfg="$ref#darwinConfigurations.$configured_host.config.home-manager.users.$configured_user"
  if [[ -n "$configured_host" && -n "$configured_user" ]] && [[ -n "$manager_bin" ]] &&
    vscode_manifest=$(nix eval --no-update-lock-file --no-write-lock-file --raw "$home_cfg.home.file.\".config/vscode/nix4vscode-extensions.json\".text") &&
    vscode_status=$("$manager_bin" _vscode doctor "$vscode_manifest" --user "$configured_user" --cli /opt/homebrew/bin/code); then
    expected=$(jq -er '.editor.expected' <<<"$vscode_status")
    actual=$(jq -r '.editor.actual // empty' <<<"$vscode_status")
    if [[ -z "$actual" ]]; then warn "VS Code CLI absent; Homebrew will install it on switch (expected $expected)"
    elif [[ "$actual" != "$expected" ]]; then warn "VS Code version differs: installed $actual; pinned $expected"
    else ok "VS Code editor version matches $expected"; fi
    if jq -e '(.install | length) == 0 and (.remove | length) == 0' <<<"$vscode_status" >/dev/null; then
      ok "VS Code default profile matches pinned extensions"
    else
      warn "VS Code extension inventory differs; review just diff before applying"
      while IFS= read -r line; do warn "VS Code $line"; done < <(
        jq -r '.install[] | if .from == null then "missing: \(.id)@\(.to)" else "version differs: \(.id)@\(.from) -> \(.to)" end' <<<"$vscode_status"
        jq -r '.installed as $current | .remove[] as $id | "undeclared: \($id)@\($current[$id])"' <<<"$vscode_status"
      )
    fi
  else bad "VS Code doctor preview unavailable"; fi
  section "FIREFOX"
  if [[ -n "$configured_host" && -n "$configured_user" ]] &&
    firefox_manifest=$(nix eval --no-update-lock-file --no-write-lock-file --raw "$home_cfg.home.file.\".config/dotfiles/firefox.json\".text") &&
    jq -e '.esrMajor != null and .esrMajor == .betterfoxMajor' <<<"$firefox_manifest" >/dev/null; then
    expected=$(jq -er .version <<<"$firefox_manifest")
    installed="$HOME/Applications/Home Manager Apps/Firefox.app/Contents/Info.plist"
    [[ -f "$installed" ]] || installed="$HOME/.nix-profile/Applications/Firefox.app/Contents/Info.plist"
    actual=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$installed" 2>/dev/null || true)
    if [[ -z "$actual" ]]; then warn "Firefox ESR not installed yet (expected $expected)"
    elif [[ "$actual" != "${expected%esr}" ]]; then warn "Firefox ESR version differs: installed $actual; pinned $expected"
    else
      user_js="$HOME/Library/Application Support/Firefox/Profiles/default/user.js"
      if [[ -f "$user_js" ]] && grep -Eq "version: $(jq -er .esrMajor <<<"$firefox_manifest")(\.[0-9]+)? ESR" "$user_js"; then
        ok "Firefox ESR $actual and Betterfox target the same major"
        if [[ "$(/bin/launchctl getenv MOZ_LEGACY_PROFILES 2>/dev/null || true)" == 1 ]]; then
          ok "Firefox GUI legacy profile environment configured (not a running-profile check)"
        else warn "Firefox GUI profile selection missing; quit Firefox, run launchctl setenv MOZ_LEGACY_PROFILES 1, then reopen"; fi
      else warn "Firefox ESR present; managed Betterfox user.js not found or does not match the pinned ESR"; fi
    fi
    # Compare declared policy with macOS defaults and the selected profile's
    # saved metadata. Never launch Firefox or print private profile contents.
    if [[ -n "$manager_bin" ]] &&
      firefox_policy=$(nix eval --no-update-lock-file --no-write-lock-file --json "$home_cfg.targets.darwin.defaults.\"org.mozilla.firefox.plist\"" 2>/dev/null) &&
      "$manager_bin" _firefox-doctor --home "$HOME" <<<"$firefox_policy"; then
      :
    else warn "Firefox policy/profile diagnostics unavailable"; fi
  else bad "Firefox ESR and Betterfox compatibility check failed"; fi
  section "IDENTITY & SHELL"
  if [[ -x /run/current-system/sw/bin/fish ]]; then fish=/run/current-system/sw/bin/fish; else fish=$(command -v fish || true); warn "Managed system Fish not installed"; fi
  if [[ -S "$HOME/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock" ]]; then ok "1Password SSH agent socket present"; else warn "1Password SSH agent socket absent"; fi
  if [[ -n "$configured_host" && "$(scutil --get LocalHostName 2>/dev/null || true)" == "$configured_host" ]]; then ok "Configured Mac hostname"; else warn "Mac hostname differs from personal configuration"; fi
else
  section "IDENTITY & SHELL"
  fish=$(command -v fish || true)
  if [[ -n "${SSH_AUTH_SOCK:-}" && -S "$SSH_AUTH_SOCK" ]]; then ok "SSH agent socket present"; else warn "SSH agent socket absent"; fi
fi
if [[ -n "$configured_user" && "$(id -un)" == "$configured_user" ]]; then ok "Configured username"; else warn "Username differs from personal configuration"; fi
if [[ -n "$fish" && -x "$fish" ]]; then
  config="${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish"
  if [[ -r "$config" ]]; then
    iso=$(mktemp -d)
    trap 'rm -rf "$iso"' EXIT
    mkdir -p "$iso/config/fish" "$iso/home"
    if [[ -d "$HOME/.nix-profile" ]]; then ln -s "$HOME/.nix-profile" "$iso/home/.nix-profile"; fi
    install -m 644 "$config" "$iso/config/fish/config.fish"
    # Config only: no universal variables, app plugins or inherited PATH.
    if env -i HOME="$iso/home" USER="$(id -un)" XDG_CONFIG_HOME="$iso/config" XDG_DATA_HOME="$iso/data" XDG_STATE_HOME="$iso/state" XDG_CACHE_HOME="$iso/cache" TERM=xterm PATH="/etc/profiles/per-user/$(id -un)/bin:/usr/bin:/bin:/usr/sbin:/sbin" "$fish" -lc 'command -q nix; and command -q nvim; and command -q mise' >/dev/null 2>&1; then
      ok "Managed Fish startup finds Nix, Nixvim and mise"
    else
      warn "Clean Fish startup could not find every managed tool"
    fi
  else warn "No generated Fish config yet"; fi
else bad "Fish missing"; fi
if command -v mise >/dev/null; then ok "mise present (runtime versions remain project-managed)"; else warn "mise not installed yet"; fi
if [[ -r "${XDG_CONFIG_HOME:-$HOME/.config}/mise/config.toml" ]]; then ok "mise config present"; else warn "mise config absent"; fi
if $interactive; then
  section "RESULT"
  if [[ "$failures" -gt 0 ]]; then status FAIL '1;91' "$failures blocking check(s); review the failures above."
  else status OK '1;92' "No blocking failures reported; review any warnings above."; fi
fi
if [[ "$failures" -gt 0 ]]; then exit 1; fi
