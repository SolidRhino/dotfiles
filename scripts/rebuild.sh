#!/usr/bin/env bash
# The preview stores only a content-addressed Nix source path, not credentials.
set -euo pipefail

mode=${1:?expected build, diff or switch}
plan=$(git rev-parse --git-path dotfiles-preview)
if [[ "$mode" == switch && ! -f "$plan" ]]; then
  just sync
fi

source_path=$(bash "$(dirname "$0")/personal-source.sh")
[[ "$source_path" == /nix/store/* && -f "$source_path/flake.lock" ]] || {
  echo "Cannot select a locked flake source" >&2
  exit 1
}
ref="path:$source_path"
username=$(jq -er .username "$source_path/identity.json")
hostname=$(jq -er .hostname "$source_path/identity.json")
system=$(uname -s)
case "$system" in
  Darwin) target=(darwin); selector=(-H "$hostname") ;;
  Linux) target=(home); selector=(-c "$username@$(uname -m)-linux") ;;
  *) echo "Unsupported platform: $system" >&2; exit 1 ;;
esac

nh() {
  nix run --no-update-lock-file --inputs-from "$ref" nixpkgs#nh -- "${target[@]}" "$1" "$ref" "${selector[@]}" --no-update-lock-file "${@:2}"
}

brew_preview() (
  [[ "$system" == Darwin ]] || exit 0
  file=$(mktemp)
  trap 'rm -f "$file"' EXIT
  nix eval --no-update-lock-file --raw "$ref#darwinConfigurations.$hostname.config.homebrew.brewfile" > "$file"
  brew_prefix=$(nix eval --no-update-lock-file --raw "$ref#darwinConfigurations.$hostname.config.homebrew.prefix")
  layout=$(bash "$source_path/scripts/check-homebrew-prefix.sh" "$brew_prefix")
  bash "$source_path/scripts/prepare-homebrew-taps.sh" preview "$brew_prefix"
  case "$layout" in
    fresh)
      echo "Fresh Homebrew prefix; nix-homebrew will install it during activation."
      echo "No existing Homebrew packages or preferences to preview."
      exit 0 ;;
    existing)
      echo "Existing official Homebrew prefix will be adopted by nix-homebrew (implementation replaced; packages retained)." ;;
    managed) ;;
    *) echo "Unexpected Homebrew layout: $layout" >&2; exit 1 ;;
  esac
  echo "Homebrew cleanup preview (no packages or preferences removed):"
  # Recent Homebrew prompts on a TTY, even without --force. Make the
  # preview non-interactive and capture output so neither input nor output
  # is a TTY; never pass --force, --install or --zap.
  status=0
  output=$(env -u HOMEBREW_NO_ASK -u HOMEBREW_BUNDLE_FORCE \
    HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ANALYTICS=1 \
    "$brew_prefix/bin/brew" bundle cleanup --file="$file" </dev/null 2>&1) || status=$?
  printf '%s\n' "$output"
  if [[ "$status" == 0 ]]; then exit 0; fi
  # Brew returns 1 for pending removals when it cannot prompt. Accept only
  # the positively identified dry-run result; propagate actual failures.
  if [[ "$status" == 1 ]] &&
    grep -Eq '^Would (uninstall |untap:)' <<<"$output" &&
    grep -Eq '^Run `brew bundle cleanup --force`( with the same options)? to make these changes\.$' <<<"$output" &&
    ! grep -Eq '^Error:' <<<"$output"; then
    exit 0
  fi
  echo "Homebrew cleanup preview failed; not activating." >&2
  exit "$status"
)

setapp_preview() {
  [[ "$system" == Darwin ]] || return 0
  setapp_apps=$(nix eval --no-update-lock-file --json "$ref#darwinConfigurations.$hostname.config.homebrew.setappApps")
  setapp_plan=$(python3 "$source_path/scripts/setapp-sync.py" plan \
    "$setapp_apps" --user "$username")
  echo "Setapp preview (no apps installed or removed):"
  jq -r 'if .ready then
    (.install[] | "Would install: " + .),
    (.remove[] | "Would remove: " + .),
    (if (.install + .remove | length) == 0 then "Declared apps already match." else empty end)
  else "Skipped: " + .reason end' <<<"$setapp_plan"
}

vscode_preview() {
  [[ "$system" == Darwin ]] || return 0
  vscode_manifest=$(nix eval --no-update-lock-file --raw "$ref#darwinConfigurations.$hostname.config.home-manager.users.$username.home.file.\".config/vscode/nix4vscode-extensions.json\".text")
  brew_prefix=$(nix eval --no-update-lock-file --raw "$ref#darwinConfigurations.$hostname.config.homebrew.prefix")
  vscode_plan=$(python3 "$source_path/scripts/vscode-sync.py" plan \
    "$vscode_manifest" --user "$username" --cli "$brew_prefix/bin/code")
  echo "VS Code extension preview (no extensions installed or removed):"
  jq -r '(.install[] | "Would install: " + .id + "@" + .to + (if .from then " (was " + .from + ")" else "" end)),
    (.remove[] | "Would remove: " + .),
    (if (.install + .remove | length) == 0 then "Pinned extensions already match." else empty end)' <<<"$vscode_plan"
}

preview() {
  rm -f "$plan"
  echo "Previewing immutable source $source_path"
  nh switch --dry
  brew_preview
  setapp_preview
  vscode_preview
  printf '%s\n' "$source_path" > "$plan"
}

case "$mode" in
  build) nh build ;;
  diff) preview ;;
  switch)
    if [[ -f "$plan" ]]; then
      if [[ "$(cat "$plan")" != "$source_path" ]]; then
        echo "Local configuration changed after preview; run just diff again." >&2
        exit 1
      fi
      # Mutable app inventory may have changed since diff; display it again.
      brew_preview
      setapp_preview
      vscode_preview
    else
      preview
    fi
    if [[ "$system" == Darwin ]]; then
      setapp_removals=$(jq -r '(.remove // []) | length' <<<"$setapp_plan")
      vscode_removals=$(jq -r '.remove | length' <<<"$vscode_plan")
      if [[ "${DOTFILES_CONFIRM_ZAP:-}" != 1 ]] ||
        [[ "$setapp_removals" -gt 0 && "${DOTFILES_CONFIRM_SETAPP_CLEANUP:-}" != 1 ]] ||
        [[ "$vscode_removals" -gt 0 && "${DOTFILES_CONFIRM_VSCODE_CLEANUP:-}" != 1 ]]; then
        if [[ ! -t 0 ]]; then
          echo "Noninteractive macOS activation requires DOTFILES_CONFIRM_ZAP=1; Setapp removals require DOTFILES_CONFIRM_SETAPP_CLEANUP=1; VS Code removals require DOTFILES_CONFIRM_VSCODE_CLEANUP=1." >&2
          exit 1
        fi
        printf 'Activate this exact configuration (including Homebrew zap and previewed Setapp and VS Code changes)? [y/N] '
        read -r answer
        [[ "$answer" == y || "$answer" == Y ]] || exit 1
      fi
    fi
    nh switch
    if [[ "$system" == Darwin ]]; then
      # Homebrew has now installed the pinned CLI. Reconcile only the plan
      # displayed to this user before activation; fail if inventory drifted.
      brew_prefix=$(nix eval --no-update-lock-file --raw "$ref#darwinConfigurations.$hostname.config.homebrew.prefix")
      python3 "$source_path/scripts/setapp-sync.py" apply \
        "$setapp_apps" --user "$username" \
        --cli "$brew_prefix/bin/setapp-cli" <<<"$setapp_plan"
      python3 "$source_path/scripts/vscode-sync.py" apply \
        "$vscode_manifest" --user "$username" \
        --cli "$brew_prefix/bin/code" <<<"$vscode_plan"
    fi
    rm -f "$plan"
    ;;
  *) echo "Unknown rebuild mode: $mode" >&2; exit 1 ;;
esac
