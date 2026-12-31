# Task runner for this repo. `just` lists the recipes, `just <recipe>` runs one.
#
# Nix tooling and the Go manager use the flake's own pins,
# so the recipes behave the same
# inside and outside `nix develop`. The entry point requires just and jq,
# both available in the devShell and Home Manager package list.
#
# Rebuilds go through `nh`, which prints a package diff before activating and
# only asks for sudo when it has to write the system profile.

set shell := ["bash", "-euo", "pipefail", "-c"]

flake := "."
user := `jq -er .username identity.json`

# Public CI fixture; local rebuilds read the separate personal configuration.
darwin_host := `jq -er .hostname identity.json`

alias b := build
alias s := switch
alias l := lint
alias u := update
alias d := diff

default:
    @just --list

# Format everything treefmt knows about (nixfmt)
fmt:
    nix fmt

# Fail on unformatted files, anti-patterns and dead code; writes nothing
lint:
    bash tests/check-public-fixture.sh
    nix fmt --no-update-lock-file -- --ci
    nix run --no-update-lock-file --inputs-from . nixpkgs#just -- --fmt --check --unstable
    nix run --no-update-lock-file --inputs-from . nixpkgs#statix -- check .
    nix run --no-update-lock-file --inputs-from . nixpkgs#deadnix -- --fail .

# Evaluate every configuration without building anything
eval:
    #!/usr/bin/env bash
    set -euo pipefail
    nix eval --no-update-lock-file --raw ".#darwinConfigurations.{{ darwin_host }}.config.system.build.toplevel.drvPath"
    echo
    for system in x86_64-linux aarch64-linux; do
      nix eval --no-update-lock-file --raw ".#homeConfigurations.\"{{ user }}@$system\".activationPackage.drvPath"
      echo
    done

# Evaluate the NixOS module against a throwaway host definition
eval-nixos:
    #!/usr/bin/env bash
    set -euo pipefail
    nix eval --no-update-lock-file --impure --raw --expr '
    let
      f = builtins.getFlake (toString ./.);
    in
    (f.inputs.nixpkgs.lib.nixosSystem {
      system = "x86_64-linux";
      modules = [
        f.nixosModules.default
        {
          nixpkgs.hostPlatform = "x86_64-linux";
          system.stateVersion = "27.05";
          boot.loader.grub.enable = false;
          fileSystems."/".fsType = "ext4";
          fileSystems."/".device = "/dev/null";
          networking.hostName = "eval-only";
        }
      ];
    }).config.system.build.toplevel.drvPath'
    echo

# Everything that can be verified without activating anything
check: lint eval eval-nixos
    nix flake check --all-systems --no-build --no-update-lock-file

# Run the native CI fixture builds and isolated smoke tests without activation
smoke:
    bash tests/check-public-fixture.sh
    nix shell --no-update-lock-file --no-write-lock-file --inputs-from . nixpkgs#python3 --command bash tests/smoke-native.sh

# System management has one implementation for both terminal and interactive use.
# Dependencies are pinned by the flake; the runtime checkout remains explicit.
[positional-arguments]
dotfiles *args:
    @nix run --no-update-lock-file .#dotfiles -- "$@"

# Soft fast-forward; never overwrite local files. Keep rebuild preflight
# non-blocking even if the packaged command itself cannot be started.
sync:
    @if ! just dotfiles sync; then echo "sync: manager unavailable, evaluating the local tree" >&2; fi

# Build only; the Go manager syncs first.
build: (dotfiles "build")

# Preview an immutable locked source and app inventory.
diff: (dotfiles "diff")

# Reuse an existing preview, or prepare one if none exists.
switch: (dotfiles "switch")

# Bootstrap diagnostics must still work when Nix itself or the flake is broken.
# Both CLI and TUI also use this same read-only implementation.
doctor:
    @bash scripts/doctor.sh

# Explicit backup of mutable macOS settings, not part of activation
backup:
    #!/usr/bin/env bash
    set -euo pipefail
    if [[ "$(uname -s)" != Darwin ]]; then
      echo "Mackup is only configured on macOS" >&2
      exit 1
    fi
    # Do not let a stale generation or a customized app definition expand the scope.
    if ! cmp -s home/mackup/mackup.cfg "$HOME/.mackup.cfg"; then
      echo "Mackup policy is missing or differs from this checkout; review and activate the updated configuration first." >&2
      exit 1
    fi
    # Every component below HOME must be an ordinary directory (or absent),
    # and the final preference an ordinary file (or absent). Mackup follows
    # aliases, including in its destination, before replacing existing files.
    check_preference_path() {
      local remaining="$1" current="$HOME" component
      while [[ "$remaining" == */* ]]; do
        component=${remaining%%/*}
        remaining=${remaining#*/}
        if [[ -z "$component" || "$component" == . || "$component" == .. ]]; then
          echo "Refusing an invalid preference path: $1" >&2
          return 1
        fi
        current="$current/$component"
        if [[ -L "$current" || ( -e "$current" && ! -d "$current" ) ]]; then
          echo "Refusing a symlink or non-directory preference ancestor: $current" >&2
          return 1
        fi
      done
      if [[ -z "$remaining" || "$remaining" == . || "$remaining" == .. ]]; then
        echo "Refusing an invalid preference path: $1" >&2
        return 1
      fi
      current="$current/$remaining"
      if [[ -L "$current" || ( -e "$current" && ! -f "$current" ) ]]; then
        echo "Refusing to back up a non-regular preference file: $current" >&2
        return 1
      fi
    }
    # The configured iCloud destination is a distinct, ordinary directory tree.
    destination='Library/Mobile Documents/com~apple~CloudDocs/Mackup-Preferences'
    for definition in home/mackup/apps/*.cfg; do
      if ! cmp -s "$definition" "$HOME/.mackup/${definition##*/}"; then
        echo "Mackup preference definition differs from this checkout: ${definition##*/}" >&2
        exit 1
      fi
      # Check both complete paths before Mackup can copy or overwrite anything.
      while IFS= read -r path; do
        [[ -z "$path" ]] && continue
        check_preference_path "$path"
        check_preference_path "$destination/$path"
      done < <(sed '1,/^\[configuration_files\]$/d' "$definition")
    done
    mackup backup --force

# Audit the policy, and on macOS exercise just backup against a synthetic HOME.
backup-test:
    python3 -B tests/test-mackup.py

# Keep the repair path usable even if an input changed before the lock did.
update:
    nix flake update
    git --no-pager diff --stat flake.lock

# Print the inputs currently locked.
inputs: (dotfiles "inputs")

# Drop old generations and collect garbage (keeps the last 5 per profile).
clean: (dotfiles "clean")

# Open a shell with nixd, nixfmt-tree, statix, deadnix, nh and just
shell:
    nix develop

# Interactive dotfiles manager uses the same packaged command.
tui: (dotfiles "tui")

# Exercise the TUI and encrypted backup/restore with disposable test keys
tui-test:
    nix shell --no-update-lock-file --inputs-from . nixpkgs#go nixpkgs#sops nixpkgs#age --command env -u GOROOT -u GOTOOLDIR GOENV=off GOTOOLCHAIN=local go -C tui test -mod=readonly ./...
