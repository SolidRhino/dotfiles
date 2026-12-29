#!/usr/bin/env bash
# Shared native build/test entry points for the public CI fixture. No activation.
set -euo pipefail

case "$(uname -s):$(uname -m)" in
  Darwin:arm64) system=aarch64-darwin ;;
  Linux:aarch64|Linux:arm64) system=aarch64-linux ;;
  Linux:x86_64) system=x86_64-linux ;;
  *) echo 'Unsupported native smoke-test platform' >&2; exit 1 ;;
esac
mode=${1:-all}
if [[ $# -gt 2 || ( -n "${2:-}" && "$2" != "$system" ) ]]; then
  echo "Expected a native $system runner; refusing cross-platform smoke tests" >&2
  exit 1
fi

# Never materialize the local personal identity or accept a modified public
# fixture. New tracked configuration can be staged before testing it.
bash tests/check-public-fixture.sh
build=(nix build --no-update-lock-file --no-write-lock-file --no-link --print-build-logs)
# Hosted CI controls its own daemon; ordinary local users cannot override
# restricted download settings and should use the existing daemon defaults.
if [[ "${GITHUB_ACTIONS:-}" == true ]]; then
  build+=(--option connect-timeout 15 --option stalled-download-timeout 90
    --option download-attempts 3 --max-silent-time 1800)
fi

check_offline() {
  "${build[@]}" ".#checks.$system.offline-tests"
}
check_manager() {
  local manager
  manager=$("${build[@]}" --print-out-paths ".#packages.$system.dotfiles")
  "$manager/bin/dotfiles" --help
}
build_generation() {
  local username hostname attr generation
  username=$(jq -er .username identity.json) || return
  hostname=$(jq -er .hostname identity.json) || return
  if [[ "$system" == aarch64-darwin ]]; then
    # Build exactly the CI fixture, without brew bundle or system activation.
    "${build[@]}" ".#darwinConfigurations.$hostname.config.system.build.toplevel" || return
    attr=".#darwinConfigurations.$hostname.config.home-manager.users.$username.home.activationPackage"
  else
    attr=".#homeConfigurations.\"$username@$system\".activationPackage"
  fi
  generation=$("${build[@]}" --print-out-paths "$attr") || return
  test -x "$generation/home-path/bin/nvim" || return
  printf '%s\n' "$generation"
}

case "$mode" in
  offline) check_offline ;;
  manager) check_manager ;;
  build) build_generation ;;
  all)
    echo "Native smoke tests on $system (public fixture; no activation)"
    check_offline
    check_manager
    generation=$(build_generation)
    if [[ "$system" == aarch64-darwin ]]; then
      bash tests/smoke-homebrew-taps.sh "$generation"
      # An installed local Refine companion must not change the clean-runner
      # editor assertion or be contacted by an isolated smoke test.
      bash tests/smoke-nixvim.sh "$generation/home-path/bin/nvim" --without-refine
    else
      bash tests/smoke-nixvim.sh "$generation/home-path/bin/nvim"
    fi
    bash tests/smoke-home.sh "$generation"
    if [[ "$system" == aarch64-darwin ]]; then
      echo 'Firefox live policy test is reserved for disposable GitHub-hosted macOS runners.'
    fi
    echo 'Native smoke tests passed.'
    ;;
  *) echo 'Usage: tests/smoke-native.sh [all|offline|manager|build] [expected-system]' >&2; exit 2 ;;
esac
