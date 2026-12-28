# Task runner for this repo. `just` lists the recipes, `just <recipe>` runs one.
#
# Nix tooling is invoked through the flake's own inputs
# (`nix run --inputs-from . nixpkgs#<tool>`), so the recipes behave the same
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
    bash scripts/check-public-fixture.sh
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

# Fast-forward to the upstream branch so `switch` sees the flake.lock CI pushed
# a few hours ago. Soft by design: a dirty tree, a diverged branch, an unreachable
# remote or a checkout without upstream prints a warning and lets the caller
# evaluate the local tree. Pulling is a convenience, never a precondition.
sync:
    #!/usr/bin/env bash
    set -euo pipefail
    # Also catches a broken `git` (the xcrun shim fails when xcode-select points
    # at a nix SDK), which must not abort a rebuild.
    if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
      echo "sync: not a git checkout, evaluating the local tree" >&2
      exit 0
    fi
    # Tracked files only, and that is the point: an untracked or ignored file
    # cannot be seen here (see the merge below), so both are caught by the merge
    # itself rather than by refusing to pull.
    if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
      echo "sync: tracked files are modified, evaluating the local tree" >&2
      exit 0
    fi
    upstream=$(git rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null) || upstream=
    if [ -z "$upstream" ]; then
      echo "sync: no upstream branch, evaluating the local tree" >&2
      exit 0
    fi
    # GIT_TERMINAL_PROMPT=0: git's credential helper shells out to `gh` via a
    # 1Password plugin, and a password prompt would hang an unattended switch
    # forever. stderr is captured rather than passed through because a
    # successful fetch still prints that plugin's warning on every switch; the
    # captured text is replayed only when the fetch fails.
    if ! err=$(GIT_TERMINAL_PROMPT=0 git fetch --quiet 2>&1); then
      echo "sync: cannot reach origin, evaluating the local tree" >&2
      printf '%s\n' "$err" >&2
      exit 0
    fi
    # Guarded: the upstream branch can be gone (`@{u}` still resolves from
    # config), and an empty count would make `[ -eq ]` fail under `set -e`,
    # turning a convenience into an abort.
    counts=$(git rev-list --left-right --count "HEAD...$upstream" 2>/dev/null) || counts=
    read -r ahead behind <<<"$counts" || true
    if [ -z "${ahead:-}" ] || [ -z "${behind:-}" ]; then
      echo "sync: cannot compare with $upstream, evaluating the local tree" >&2
      exit 0
    fi
    if [ "$behind" -eq 0 ]; then
      exit 0
    fi
    if [ "$ahead" -ne 0 ]; then
      echo "sync: $ahead local commit(s) diverge from $upstream, evaluating the local tree" >&2
      exit 0
    fi
    before=$(git rev-parse HEAD)
    # Two separate data-loss holes, both of which `--ff-only` alone lets through:
    #
    # 1. `git status --untracked-files=no` above cannot see ignored files, and a
    #    fast-forward overwrites them without a word. Measured: a local
    #    `secret.conf` listed in .gitignore was replaced by the upstream copy on
    #    a plain `git merge --ff-only`. `--no-overwrite-ignore` turns that into
    #    the same abort an untracked collision gets.
    # 2. An untracked file where the incoming commit writes one aborts already,
    #    and that abort is a real conflict with local work, so it warns rather
    #    than failing the rebuild.
    if ! git merge --ff-only --quiet --no-overwrite-ignore "$upstream"; then
      echo "sync: fast-forward to $upstream would overwrite a local file, evaluating the local tree" >&2
      exit 0
    fi
    git --no-pager log --oneline --no-decorate "$before..HEAD"

# Build the current host's configuration without activating it
build: sync
    bash scripts/rebuild.sh build

# Preview an immutable, locked source snapshot, including Homebrew, Setapp and VS Code changes
diff: sync
    bash scripts/rebuild.sh diff

# Reuse the preview, or prepare one if none exists
switch:
    bash scripts/rebuild.sh switch

# Inspect prerequisites without activating or installing anything
doctor:
    bash scripts/doctor.sh

# Explicit backup of mutable macOS settings, not part of activation
backup:
    @if [ "$(uname -s)" != Darwin ]; then echo "Mackup is only configured on macOS"; exit 1; fi
    mackup backup --force

# Refresh flake.lock; review the diff, then commit it
update:
    nix flake update
    git --no-pager diff --stat flake.lock

# Print the inputs currently locked
inputs:
    @nix flake metadata --json | jq -r '.locks.nodes | to_entries[] | select(.key | test("^(nixpkgs|nix-darwin|nix-homebrew|brew-src|brew-tap-.*|home-manager|nixvim|nix4vscode|firefox-darwin|betterfox|omp-nix|claude-code-nix)$")) | "\(.key): \(.value.locked.rev[0:7]) \(.value.locked.lastModified | todate)"'

# Drop old generations and collect garbage (keeps the last 5 per profile)
clean:
    nix run --inputs-from . nixpkgs#nh -- clean all --keep 5

# Open a shell with nixd, nixfmt-tree, statix, deadnix, nh and just
shell:
    nix develop

# Interactive dotfiles manager; all activation remains in the existing recipes
tui:
    nix shell --no-update-lock-file --inputs-from . nixpkgs#go nixpkgs#sops nixpkgs#age nixpkgs#python3 nixpkgs#just nixpkgs#jq --command env -u GOROOT -u GOTOOLDIR GOENV=off GOTOOLCHAIN=local go -C tui run -mod=readonly . --repo ..

# Exercise the TUI and encrypted backup/restore with disposable test keys
tui-test:
    nix shell --no-update-lock-file --inputs-from . nixpkgs#go nixpkgs#sops nixpkgs#age nixpkgs#python3 --command env -u GOROOT -u GOTOOLDIR GOENV=off GOTOOLCHAIN=local go -C tui test -mod=readonly ./...
