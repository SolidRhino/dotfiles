# Repository Guidelines

Personal dotfiles as a single Nix flake. One pin builds the macOS machine, Linux desktops and, through an exported module, a NixOS server. Home Manager owns every user config file; nix-darwin owns Homebrew, App Store apps and PAM.

The Nix modules are the declarative configuration. The optional Go TUI under tui/ wraps the existing commands and SOPS/age; it must never duplicate rebuild logic, store plaintext in Git, or bypass activation confirmations.

## Project Overview

- **Scope:** `flake.nix` exposes three consumers of one Home Manager tree — nix-darwin (macOS, wraps HM), standalone HM (any Linux distro), and `nixosModules.default` (server / Linux desktops).
- **What it manages:** fish, starship, zoxide, atuin, mise, direnv, tmux, git (including SSH commit signing), ssh, mackup, the Setapp bundle list and automatic install/removal on macOS, omp (the oh-my-pi coding agent), and the Homebrew cask inventory.
- **What it deliberately does not manage:** live application state — `~/.config/opencode`, `~/.config/nvim`, mise runtimes under `~/.local/share/mise`, tmux plugins (read from the store), SSH keys, Atuin login state, and any credential.
- **Size:** ~1310 lines of Nix across 17 files, plus a 144-line justfile. Deliberately small; do not add abstraction layers.

## Architecture & Data Flow

```
flake.nix  (username, hostname, mkLinuxHome, devTools)
├── inputs: nixpkgs (nixos-unstable), home-manager, nix-darwin, omp-nix, claude-code-nix
│     every input follows nixpkgs, so there is exactly one pin
├── darwinConfigurations."dotfiles-ci"
│     specialArgs { username }
│     hosts/darwin.nix + home-manager.darwinModules.home-manager
│     └── users.dotfiles-ci.imports = [ ./home/default.nix ]
│         extraSpecialArgs { username, omp-nix, claude-code-nix }
├── homeConfigurations."dotfiles-ci@{x86_64,aarch64}-linux"
│     mkLinuxHome → home/standalone.nix → ./home/default.nix
├── nixosModules.default = import ./modules/nixos.nix { self, home-manager, username, omp-nix, claude-code-nix }
│     └── home-manager.users.${username}.imports = [ self.homeModules.default ]
├── homeModules.default = ./home/default.nix
├── formatter.* = nixfmt-tree
└── devShells.*.default = mkShell { packages = devTools … }
```

**Key modules.** `home/default.nix` is the single shared root: it imports twelve sibling modules and sets `stateVersion`, `sessionPath`, `sessionVariables`, `xdg.enable`, `programs.home-manager.enable` and `programs.fish.enable`. Each `home/modules/*.nix` owns exactly one program (or one package list) and its target files:

| Module | Owns | Target paths |
|---|---|---|
| `packages.nix` | — (`home.packages`) | CLI packages; Darwin and Linux lists split by `isDarwin`/`isLinux` |
| `dev.nix` | — (`home.packages`) | nixd, nixfmt(-tree), statix, deadnix, nh, just; `nix-output-monitor` on Linux only |
| `fish.nix` | `programs.fish` | `~/.config/fish/config.fish` |
| `starship.nix` | `programs.starship`, `programs.zoxide` | `~/.config/starship.toml` |
| `atuin.nix` | `programs.atuin` | `~/.config/atuin/config.toml` |
| `mise.nix` | `programs.mise` | `~/.config/mise/config.toml` |
| `direnv.nix` | `programs.direnv` | direnv's own config; `enableGitIntegration = false` |
| `tmux.nix` | `programs.tmux` | `~/.config/tmux/tmux.conf` + four `conf.d/*.conf` |
| `git.nix` | `programs.git` | `~/.config/git/config`, `git/ignore`, `git/allowed_signers` |
| `ssh.nix` | `programs.ssh` | `~/.ssh/config` |
| `omp.nix` | — (`programs.omp.*`) | imports the module from `omp-nix`, pins `package`, and holds the declarative settings (~150 lines of data) |
| `misc.nix` | `home.file` | `~/.hushlogin`, `~/.mackup*`, `fish/conf.d/op-plugins.fish` |

**Data flow for a rebuild:** `just switch` → `dotfiles switch` (`tui/internal/rebuild`) → `nh darwin switch path:/nix/store/<snapshot> -H dotfiles-ci --no-update-lock-file` → nix evaluates `flake.nix` → `hosts/darwin.nix` (PAM, system fish) + `modules/darwin/homebrew.nix` (nix-homebrew setup, Brewfile) + `home/default.nix` tree → activation writes `/etc` via `/etc/static`, installs `~/.nix-profile`, then runs the Home Manager activation which symlinks every target into the store. The one exception is omp's config: a `home.activation` step *copies* it, because omp needs to rewrite it at runtime.

**Argument passing.** `username`, `omp-nix` and `claude-code-nix` reach module heads through `specialArgs` (nix-darwin), `extraSpecialArgs` (Home Manager, at all three call sites) and as bound arguments to `nixosModules.default`. Modules take what they need: `_:` when nothing (`starship`, `atuin`, `direnv`), `{ pkgs, ... }` (`git`, `ssh`), `{ pkgs, lib, ... }` (`dev`, `fish`, `misc`, `mise`, `tmux`), `{ pkgs, lib, claude-code-nix, ... }` (`packages`), `{ pkgs, omp-nix, ... }` (`omp`), `{ username, ... }` (`default`, `standalone`, `hosts/darwin.nix`).

**Platform splits live in the modules,** not the hosts: `lib.optionalAttrs pkgs.stdenv.hostPlatform.isDarwin` for macOS-only data (Mackup, the `op-ssh-sign` path, global developer tools) and `lib.optionals … isLinux` for Linux-only packages.

## Key Directories

| Path | Purpose |
|---|---|
| `flake.nix` | Inputs, `let` bindings (`username`, `hostname`, `darwinSystems`, `linuxSystems`, `allSystems`, `mkLinuxHome`, `devTools`), all outputs |
| `hosts/` | Per-machine system config; `darwin.nix` (PAM, system fish, `nix.enable = false`) |
| `modules/` | Reusable NixOS and nix-darwin system modules; `darwin/homebrew.nix` manages Homebrew, and `darwin/setapp.nix` declares Setapp apps |
| `home/` | The user configuration: `default.nix` (root), `standalone.nix` (Linux entrypoint), `files/` (verbatim data), `modules/*.nix` |
| `home/files/starship.toml` | Verbatim Starship config, parsed with `fromTOML` so the TOML shape survives |
| `.omp/mcp.json` | `uvx mcp-nixos` MCP server for live NixOS/nixpkgs/HM docs |
| `.envrc` | `use flake` — the tracked entry point for direnv/nix-direnv, and the only env mechanism that survives the `nix flake show` JSON change |
| `.github/workflows/update-flake-lock.yml` | Four group updates a day (foundation, Homebrew + nix4vscode, OMP, Claude Code); manual full/group update. Publishes only after exact-tree native attestations; group-specific `flake-lock` issues track failures |
| `.github/workflows/check.yml` | Runs `just check` plus native Home Manager builds on x86_64/aarch64 Linux and nix-darwin/Home Manager builds on Apple Silicon; smoke-tests the Nixvim from each generation. Reused for scheduled candidates; isolated VS Code install smoke on Apple Silicon; no activation. |
| `.github/dependabot.yml` | Weekly PRs for immutable action SHAs (release version comments retained); flake inputs are not its concern |
| `justfile` | Every operational command; nothing is run by hand |

## Development Commands

Run through `just`. Each recipe resolves tools via `nix run --inputs-from . nixpkgs#<tool>`, so it behaves the same inside and outside `nix develop`.

`build`, `diff` and `switch` depend on `sync`, which fast-forwards the checkout to its upstream first. It is deliberately soft: a modified tracked file, local commits ahead of upstream, an unreachable remote, a missing upstream or a blocked fast-forward each print a `sync:` line on stderr and evaluate the local tree anyway — pulling must never abort a rebuild. Only a clean, behind-only checkout is merged, and if it was, the pulled commits are printed. Its output is silent when the checkout is already current.

**`sync` never overwrites a local file, tracked or not.** `git status --untracked-files=no` cannot see ignored files, and a fast-forward replaces them silently — measured on a `.gitignore`d `secret.conf`. The merge therefore runs with `--no-overwrite-ignore`, which turns an ignored collision and an untracked collision into the same abort-then-warn branch. A hand-run `git pull` has neither guard, so do not use it as a shortcut.

| Command | Effect | Mutates state? |
|---|---|---|
| `just` | List recipes | no |
| `just sync` | Fast-forward to upstream if clean; called by `build`, `diff` and `switch` | checkout |
| `just fmt` | `nix fmt` → treefmt/nixfmt over the repo | files |
| `just lint` / `l` | `nix fmt -- --ci`, `just --fmt --check --unstable`, `statix check .`, `deadnix --fail .` | no |
| `just eval` | Evaluate darwin toplevel + both Linux HM activation packages | no |
| `just eval-nixos` | Evaluate `nixosModules.default` against a throwaway host | no |
| `just check` | `lint` + `eval` + `eval-nixos` + `nix flake check --all-systems --no-build --no-update-lock-file` | no |
| `just build` / `b` | `sync`, then build current host via `nh` | checkout, store only |
| `just diff` / `d` | `sync`, then immutable preview and Homebrew/Setapp cleanup report, saves source under Git metadata | checkout |
| `just switch` / `s` | Reuse exact preview or sync once and preview, confirm macOS zap and Setapp cleanup, activate via `nh`, then sync Setapp | checkout, **system and home** |
| `just doctor` | Read-only prerequisite, app/extension inventory and isolated startup checks | temporary files only |
| `just backup` | Explicit Mackup backup (macOS only) | mutable backup data |
| `just update` / `u` | `nix flake update` + lockfile diffstat — for an out-of-band bump; CI does the scheduled ones | lockfile |
| `just clean` | `nh clean all --keep 5` | **deletes generations** |
| `just inputs` | Locked revisions for nixpkgs, nix-darwin, nix-homebrew, brew-src, Home Manager, Nixvim, OMP and Claude Code | no |
| `just shell` | `nix develop` (or `direnv allow .` once, then it loads on `cd`) | no |

`build`, `switch` and `diff` branch on `uname -s`: Darwin → `nh darwin … -H dotfiles-ci`, Linux → `nh home … -c "dotfiles-ci@$(uname -m)-linux"`, anything else exits 1. `build` and `diff` run `sync` first. `switch` reuses a saved preview without syncing, or syncs once and previews when none exists; it refuses a changed source. The target is the immutable snapshot of public source combined with the non-secret local personal JSON, not the checkout. Never put personal data in the tracked fixture or put secrets in either JSON.

**`just switch` executes the justfile it started with.** `sync` can fast-forward the justfile itself, but `just` has already parsed it; the new recipes apply from the next invocation. The rebuild script captures a fresh immutable source after any sync, combines it with local personal.json, and derives host identity from that source.

```bash
just check                  # lint and evaluate every configuration
just switch                 # preview/reuse exact snapshot + routine activation
```

**Setapp:** `homebrew.setappApps` in the local personal JSON is the single declared app list; `modules/darwin/setapp.nix` defines the local option and generates `~/.setapp/bundle` through Home Manager. `tui/internal/setapp` previews only when Setapp and its local catalogue exist, after which the Go rebuild manager reconciles exactly the approved inventory as the configured user following successful macOS activation. A failed install prevents removals; inventory drift aborts. Never replace standalone versions or invoke a broad cleanup against a changed inventory. For unattended removals explicitly set `DOTFILES_CONFIRM_SETAPP_CLEANUP=1` in addition to the existing Brew confirmation. The unofficial CLI uses an older agent on recent Setapp versions; do not activate or download apps in CI.

## Code Conventions & Common Patterns

- **Formatting:** nixfmt (RFC 166) via `nixfmt-tree`, which is also the flake `formatter`, so bare `nix fmt` works and `nix fmt -- --ci` checks. 2-space indent, one attribute per line, trailing `;`. The justfile is formatted by `just --fmt --unstable`.
- **Comments explain _why_, never _what_.** Every non-obvious option carries an invariant, and several comments record a *measured* fact rather than a belief. Examples worth imitating: why `nix.enable = false` (`hosts/darwin.nix:13`), why `onActivation.cleanup = "zap"` (`modules/darwin/homebrew.nix`), why `enableFishIntegration = false` (`modules/darwin/homebrew.nix`, Home Manager owns the Fish integration; the old byte-identical `environment.etc` check is recorded in history), why `useUserPackages = false` (`flake.nix:100`), why `enableDefaultConfig = false` (`home/modules/ssh.nix:11`).
- **One owner per target path.** Never declare the same file through two options. Known collisions: `programs.direnv.enableGitIntegration` vs `programs.git.ignores` (both write `~/.config/git/ignore`); `programs.delta` vs manual `core.pager`/`diff.external`; `homebrew.enableFishIntegration` vs `fish.nix`'s own `brew shellenv`. Each is resolved by disabling one side, with the reason in a comment.
- **Programs go through their Home Manager module** — `programs.fish`, `programs.starship`, `programs.zoxide`, `programs.atuin`, `programs.mise`, `programs.direnv`, `programs.tmux`, `programs.git`, `programs.ssh`, `programs.omp`. Never `xdg.configFile` a path a module already owns, and never list its package in `packages.nix`.
- **Module head shapes matter to linters.** Modules needing nothing use `_:`; an empty pattern `{ ... }:` is flagged by statix as `empty_pattern`.
- **Ordering is explicit when order is load-bearing.** `fish.nix` wraps `shellInit` in `lib.mkBefore` so Determinate's `nix-daemon.fish`, `brew shellenv` and the `~/.nix-profile/bin` prepend run before other init. `tmux.nix` uses the ordinals documented in its header: HM base 500, fragments 750, plugin blocks 1000, `extraConfig` 1500.
- **`programs.git.settings` is a list of attrset fragments** to control INI section order — needed for the credential helpers, where an empty-string `helper` must precede `!gh auth git-credential`, and to keep `[user]` from being emitted twice.
- **Platform splits** use `lib.optionals pkgs.stdenv.hostPlatform.isLinux [ … ]`, not `isDarwin`, for package lists; `lib.optionalAttrs isDarwin { … }` for whole attribute sets.
- **Naming:** scopes are lowercase single words (`flake`, `mcp`, `home`, `darwin`, `nixos`, `agents`, `fish`, `git`, `omp`, `plans`).
- **Commit messages:** full gitmoji set, then Conventional Commits — `<emoji> <type>(<scope>): <imperative lowercase subject>`, no trailing period. Observed scopes: `darwin` (5), `fish` (4), `agents` (4), `plans`, `home`, `flake`, `omp`, `mcp`, `git`. Types in use: `feat`, `fix`, `docs`, `config`, `refactor`, `chore`. Body only when a change spans several things.
  ```
  ✨ feat(omp): manage omp and its settings through home-manager
  🐛 fix(git): configure allowedSigners so signatures verify
  🔧 config(darwin): make nix's fish the login shell
  ```

### Hard constraints

1. **New files must be staged before evaluating.** The flake reads the Git tree, so an untracked `home/modules/*.nix` fails with `path '…' does not exist`. `git add` first. The same applies to `.envrc`: `use flake` evaluates the flake from Git, so an untracked `.envrc` only works by accident.
2. **`nix.enable = false` on the Mac.** Determinate Nix owns `/etc/nix/nix.conf` and the daemon; letting nix-darwin manage Nix aborts activation on purpose. Consequence: `nix.settings` cannot be used to add a substituter — Determinate's own `/etc/nix/nix.custom.conf` (included from `nix.conf`) is the supported place.
3. **Two `useUserPackages` values, both deliberate:** `false` on darwin (packages land in `~/.nix-profile`, which `fish.nix` prepends so Nix beats Homebrew duplicates) and `true` on NixOS (`/etc/profiles/per-user`). Do not unify them.
4. **`homebrew.onActivation.cleanup = "zap"`; the declaration must stay exhaustive.** Activation runs `brew bundle --cleanup --zap --force-cleanup`, so anything installed but undeclared is removed on every switch, casks with `brew uninstall --zap`. Adding a Homebrew package without declaring it means it disappears at the next `just switch`. Before changing anything here, check the blast radius via `just diff`; its noninteractive Brew cleanup report cannot accept a removal prompt. This was only turned on after `casks` (60), `taps` (6) and `brews` (5) became exhaustive and that dry run reported no packages to remove. Those were the counts at the time; the declaration previously reached 60/5/4 after `nzbfast` and its tap were dropped. The historical dry run reported only `Would untap: nzbfast/tap`, no formula or cask removals; always re-check against the current inventory.
5. **Homebrew installs GUI apps only, plus five declared formulae.** `casks` currently contains 62 entries and `masApps` 19; the inventory was originally verified against `brew list --cask` / `mas list`. `brews` holds only what nixpkgs cannot supply, plus the fish fallback and the pinned `maximlevey/tap/setapp-cli` formula: `tree-sitter-cli` (pkgs `tree-sitter` ships an older CLI than the local grammars expect), `grip`/`gnuplot` (both `throw`/broken on aarch64-darwin), and `fish` — the Homebrew fish kept as an emergency fallback for the Nix login shell, which must now be declared because cleanup would otherwise uninstall it. Trust is granted per package, never per tap: third-party casks carry a `user/repo/name` prefix so nix-darwin emits a package-level `trusted: true`, and `homebrew.taps` is derived from the exact nix-homebrew tap map as a canonical short-name list.
6. **Three independent `stateVersion`s:** `home.stateVersion = "27.05"` (string, `home/default.nix:29`), `system.stateVersion = 7` (nix-darwin integer, `hosts/darwin.nix:20`), and the NixOS host's own. Bump only deliberately.
7. **The login shell is `/run/current-system/sw/bin/fish`.** Two Nix options produce it: `environment.shells = [ pkgs.fish ]` writes the `/etc/shells` entry, and `environment.systemPackages = [ pkgs.fish ]` makes the path exist (the `shells` option does not install the package — register both or lose login). The account's `UserShell` is set with `chsh`/`dscl` by hand, **not** `users.users.*.shell`: that write lives inside the activation block guarded by `users.knownUsers`, which is empty on purpose, so a `shell` setting there would silently do nothing.
8. **`programs.fish.enable` is never set in nix-darwin.** nixpkgs' fish resolves `$__fish_sysconf_dir` to its own store `etc/fish`, so the `/etc/fish` that option writes is never read. `homebrew.enableFishIntegration = false` for the same reason. Home Manager owns `~/.config/fish/config.fish`, which fish does read via `XDG_CONFIG_HOME`.
9. **`fish.nix` sources Determinate's `nix-daemon.fish` itself.** Determinate writes its fish hook to `/opt/homebrew/etc/fish/conf.d/nix.fish`, which only Homebrew's fish reads. Since the login shell became Nix's fish, nothing else put `nix` on PATH — a login shell started it fine but `nix` was unknown without the inherited PATH. `fish.nix` therefore sources `/nix/var/nix/profiles/default/etc/profile.d/nix-daemon.fish`. Verify with `env -i … fish -lc 'command -s nix'`, never from a shell that already has Nix on PATH.
10. **`fish.nix` appends `~/.cargo/bin` declaratively, for Linux.** The Darwin host also inherits that directory from the universal `fish_user_paths`, so on this Mac the append looks redundant and was once removed on that basis. It is not redundant: the Linux configurations have no universal variables, so removing it left hand-installed Cargo tools off PATH entirely.
11. **`env -i` is not enough to test fish startup.** It clears the environment but not fish's *universal* variables, which live in `~/.config/fish/fish_variables` and are always loaded. On this Mac that file contains `fish_user_paths` with `~/.cargo/bin` and `~/.local/bin`, so a startup assertion can pass purely on inherited state and prove nothing. To test what `shellInit` actually does, point `XDG_CONFIG_HOME` at a fresh directory containing only a copy of the generated `config.fish`:
    ```bash
    ISO=$(mktemp -d) && mkdir -p "$ISO/fish"
    # install, not cp: the store copy of config.fish is read-only
    install -m 644 ~/.config/fish/config.fish "$ISO/fish/config.fish"
    env -i HOME="$HOME" XDG_CONFIG_HOME="$ISO" USER="$USER" TERM=xterm \
      PATH=/usr/bin:/bin:/usr/sbin:/sbin /run/current-system/sw/bin/fish -lc 'set -U | grep -c path; echo $PATH'
    rm -rf "$ISO"
    ```
    `mktemp -d`, never `mkdir -p /tmp/iso`: a fixed path is reused on the second run and fish will happily load a `fish_variables` left there by the first, which reintroduces exactly the inherited state this test exists to exclude. `set -U` must report no `path` entries for the result to mean anything.
12. **Secrets never enter the flake or the store.** Only the _public_ git signing key is declared; the private half lives in the 1Password agent. SSH keys, `~/.config/op/plugins.sh`, Atuin login state and OAuth tokens stay app-owned.
13. **Commit signing needs both the key and the allowed-signers list.** `user.signingkey` is the public key, but without `gpg.ssh.allowedSignersFile` verification fails with "No signature" even though commits carry a valid `gpgsig` header. `git.nix` sets `programs.git.signing.allowedSigners`; its first column must equal `user.email` exactly, because Git passes the committer email to `ssh-keygen -I`. Do **not** set `signing.key` — that writes `user.signingKey` and would overwrite the key with the email.
14. **The `programs.omp` module lives in `omp-nix`, not here.** `home/modules/omp.nix` only does `imports = [ omp-nix.homeManagerModules.default ]`, pins `package`, and supplies the settings data. The option declarations and the activation step ship next to the binary they describe, because the copy-not-symlink rule is a property of that binary.
15. **omp's config is copied, not symlinked.** omp takes an flock sidecar next to `~/.omp/agent/config.yml` and rewrites it atomically; a store symlink makes both fail with EACCES. The module therefore uses a literal `{ before; after = [ "writeBoundary" ]; data = …; }` DAG entry rather than `lib.hm.dag.entryAfter` — `lib.hm` exists only on the lib Home Manager extends, so the helper throws under a bare `lib.evalModules`, which is exactly how `omp-nix`'s own `checks` evaluates it. Consequence: any `programs.omp.settings` value is overwritten on every switch, and anything omp persists at runtime (`/settings`) is reset.
16. **`omp-nix` is a flake input, not a nixpkgs attribute.** It ships the upstream release binary and refreshes every two hours; nixpkgs builds omp from Rust source and lags stable, and upstream refuses to publish a cache. Its module defaults `package` to that binary, so the pin is what keeps a switch from compiling Rust and Swift. `just inputs` does not list it.
17. **`claude-code-nix` is a flake input too.** `home/modules/packages.nix` takes `claude-code-nix.packages.${system}.default` rather than the nixpkgs attribute: it is Anthropic's own native (Bun) binary, rebuilt within an hour of a release, while nixpkgs trails by weeks. The flake instantiates its own `pkgs` with `allowUnfree = true`, so this repo needs no unfree setting; its `nixpkgs` still follows ours. `just inputs` does not list it.
18. **Single source of truth:** `identity.json` is the public CI fixture. The local personal JSON defines the real username, hostname, Git signing identity, SSH aliases and app inventory. Schema version 1 is explicit in the fixture and new backups; unversioned legacy input is version 1 and must remain recoverable. Reject unsupported schema versions before writing or evaluating; `nix/dev-tools.nix` defines the dev tools, with the monitor omitted from the Darwin Home Manager profile only. The gitEmail/publicKey relationship remains in `git.nix`.

## Important Files

| File | Why it matters |
|---|---|
| `flake.nix` | Entry point: seven primary inputs, `username`/`hostname`, all outputs, HM wiring at three call sites |
| `hosts/darwin.nix` | `nixpkgs.hostPlatform`, `nix.enable = false`, `system.primaryUser`, `system.stateVersion`, `environment.shells`/`systemPackages` (system fish), `security.pam.services.sudo_local` |
| `modules/nixos.nix` | Curried NixOS+HM module: user account, HM wiring, `programs.fish`, experimental features |
| `home/default.nix` | Shared user root: twelve imports, `stateVersion`, session PATH/variables, `programs.fish.enable` |
| `home/standalone.nix` | Linux entrypoint; the only place `home.homeDirectory` is set |
| `home/modules/fish.nix` | Aliases, abbreviations, Determinate's `nix-daemon.fish`, brew `shellenv`, `~/.nix-profile/bin` precedence |
| `home/modules/git.nix` | Fragmented `programs.git.settings`, SSH signing with `allowedSigners`, global ignore list |
| `home/modules/omp.nix` | Imports `omp-nix`'s `homeManagerModules.default`, pins the package, and holds the declarative config (~150 lines of data) |
| `home/modules/tmux.nix` | Plugin list and fragment ordinals; `bind f` uses the plugin's store path, `bind e` hardcodes `$HOME/Code/nix-dotfiles` |
| `justfile` | All operational commands and aliases |

## Runtime/Tooling Preferences

- **Nix with flakes.** macOS uses Determinate Nix; Linux needs `experimental-features = nix-command flakes`, which `modules/nixos.nix` sets.
- **`just` and `jq` are prerequisites.** Both are available from the dev shell and Home Manager. Nix tools resolve through the flake.
- **`nh` drives rebuilds** — package diff before activating, sudo only when writing the system profile. Do not reintroduce raw `darwin-rebuild` / `home-manager switch` in recipes. First activation on a fresh Mac needs `sudo` for `/etc`, `/etc/static` and the system profile.
- **`nixfmt-tree` rather than `nixfmt`** is what makes bare `nix fmt` argument-free. Note the binary names differ from the attribute names: `nixfmt-tree` installs `treefmt`, and `nix-output-monitor` installs `nom`. `command -v nixfmt-tree` failing inside the devShell is expected.
- **`nix flake show --json` is not parseable the old way.** Nix 2.35 (what Determinate ships) wraps every output in an `{"inventory": …, "version": 2}` envelope, so `JSON.parse(stdout).devShells` is `undefined`. Extensions that do that — including `arrterian.nix-env-selector` 1.3.2, still the latest release — report "No devShells found in flake" even though `devShells.aarch64-darwin.default` is correct. `.envrc` + direnv is the workaround; never "fix" this by changing the flake's output shape.
- **`nix fmt` misbehaves inside a direnv/nix shell** that has `IN_NIX_SHELL` set: it can treat the store as the tree root and walk tens of thousands of files. Run `just lint` from a plain login shell when that happens.
- **Linux cannot be activated from macOS.** Evaluate only; builds need a Linux builder or the target machine.
- **`.omp/mcp.json`** configures the `nixos` MCP server (`uvx mcp-nixos`) for live package and option lookups — prefer it over guessing an attribute path or option name.
- **Git's own binary can be missing from an odd PATH.** `/usr/bin/git` is an xcrun shim; if `xcode-select -p` points at a nix SDK it fails. The real binary is `/Applications/Xcode.app/Contents/Developer/usr/bin/git`.

## Testing & QA

`just check` is the local lint/evaluation gate. `check.yml` additionally builds a native Home Manager generation on each Linux architecture and the nix-darwin system and Home Manager generation on Apple Silicon, then starts the installed Nixvim headlessly and checks the generated Fish, tmux, Git and OMP configurations with isolated state. It is reused by `update-flake-lock.yml` so every scheduled candidate is checked the same way. CI never activates a real machine. On ARM Linux the editor is also smoke-tested early against the exact locked Nixvim package exposed in `checks`, with explicit startup/Obsidian/Refine failures and a bounded verbose log. Linux hosted runners free unused preinstalled SDKs only on disposable VMs; macOS gets a 90-minute native-job limit and Nix builds bound stalled downloads and silent builders. The local commands are:

```bash
just lint    # format check, justfile check, statix, deadnix — fail-fast, first failure wins
just check   # lint, eval darwin + both Linux HM configs, eval nixosModules.default, flake check all systems
just diff    # what `switch` would change, without touching anything
```

- **A change is verified** when `just check` and the native CI builds/smoke tests pass, and `just diff` shows the expected package delta. Nix builds do not validate actual macOS activation or mutable Homebrew state.
- **Pure refactor or rename:** `just check` is the local verification, with CI builds before merging.
- **Behaviour change:** `just switch`, then check the generated artefact directly rather than trusting the module:
  ```bash
  git config --show-origin --get core.pager      # → delta, from ~/.config/git/config
  git log --show-signature -1                    # → Good "git" signature for …
  ssh -G router                                  # → user router
  /run/current-system/sw/bin/fish -lic 'abbr --show g; type -P nvim; printf "%s\n" $EDITOR'
  tmux -L test new-session -d -s check && tmux -L test show-options -gv prefix
  omp config get modelRoles                       # → the whole record on one JSON line
  ```
- **Editing `modules/nixos.nix`:** always re-run `just eval-nixos`. It instantiates a throwaway `nixosSystem`, the only way a broken NixOS module surfaces without a server.
- **New Nix files must pass `just fmt`** and be clean under `statix`/`deadnix` — fix the finding, do not suppress it.
- **Watch for `*.hm-backup` after a switch.** It means Home Manager displaced an unmanaged file. Read the backup before deleting: on this machine that is how a real `**/.claude/settings.local.json` ignore entry was nearly lost.
- **Compare a translated config against the original with the program's own parser**, not by eye and not with a YAML library. For omp that is `omp config get <key>` on both files; a YAML 1.1 reader such as Ruby's disagrees with omp on `on`/`off`, which are enum values there, not booleans. `omp config get` resolves only the keys `omp config list` prints: a `record` such as `modelRoles` must be taken whole, because a dotted child key (`modelRoles.advisor`) fails with `Unknown setting`.
- **The lockfile bump commits directly only after exact-tree validation; it does not open a PR.** A bot push using `GITHUB_TOKEN` does not trigger a push check. The read-only prepare job uploads a candidate lockfile and records the exact Git tree, then the reusable native CI jobs lint, evaluate and build that tree. Each successful native job uploads a tree attestation for the current attempt. The separate write-permission publish job verifies all three attestations and the candidate tree, commits only `flake.lock`, and pushes the exact tested commit by fast-forward. It never rebases onto an untested main; a concurrent commit, failure, cancellation, or missing runner attestation means no publish. The next schedule retries from the new main. A test-branch dispatch validates but never publishes or touches the issue tracker.
- **The lockfile bump is automatic, and so is the pull.** `update-flake-lock.yml` runs five group updates per day — foundation at 00:17, Firefox ESR + Betterfox at 03:17, Homebrew + nix4vscode at 06:17, OMP at 12:17, and Claude Code at 18:17 UTC; manual dispatch can select any group or all inputs. Unchanged locks skip all native builds. `just diff` and `just build` first use safe sync; `just switch` only syncs if no saved preview exists. The Go rebuild manager records the immutable source from a successful preview under Git metadata and refuses to activate if the local tracked source differs. It invokes nh on that exact source with lock updates disabled and displays the generated Brewfile's cleanup report without force before switching. Interactive macOS use confirms activation; unattended use requires `DOTFILES_CONFIRM_ZAP=1 just switch`. The Brew preview has no TTY on stdin or stdout, and accepts a nonzero result only when Brew explicitly reports pending cleanup. Fresh empty prefixes require no cleanup preview and are installed by nix-homebrew during activation. Zap remains unchanged. CI never activates GUI apps.
- **The recurring issue is the update's visible status.** Failed or incomplete validation/publication opens or comments on the corresponding group-specific `flake-lock` issue, linking the run and job statuses. Check job logs before treating runner unavailability or a concurrent main change as a code failure. A successful publication or a verified no-op resolves only its group. A full-input run can resolve legacy ungrouped issues; an unrelated successful group must not close them. Only main touches the tracker.
- **The issue lookup is deliberately not a single query.** Both the REST list and `gh issue list` (search) were measured lagging a write: two failures 3 s apart filed two issues. The step therefore retries the list with a 2 s backoff and closes any extra matches, keeping the oldest. Closing also walks every match, so a duplicate left behind clears on the next green run. Do not "simplify" this back to one `gh issue list` call.
- **Expected environmental failures, not code bugs:** `path … does not exist` for unstaged new files; `nh` reporting on `/run/current-system` before the first activation; any Linux build attempt from macOS.

### Manual, once per machine

None of these run during activation:

| Step | Command |
|---|---|
| Login shell | `chsh -s /run/current-system/sw/bin/fish` (or, without an account password: `sudo dscl . -create "/Users/$(id -un)" UserShell /run/current-system/sw/bin/fish`). Use the literal path, never `which fish` — that resolves to whichever shell is current. Do this **after** a switch that put fish in `systemPackages`, or you point your account at a missing binary. |
| GitHub CLI via 1Password | `op plugin init gh` (sourced by `fish/conf.d/op-plugins.fish` if present) |
| Atuin login | `atuin login` |
| mise runtimes | `mise install` |
| App Store apps | sign in to the App Store; IDs are in the local personal configuration under `homebrew.masApps` |
| Docker provider | Launch OrbStack (Homebrew cask) once to finish setup; verify `docker context ls` and `docker info` before running DDEV. Client/Buildx/Compose stay Nix-managed; do not delete or migrate the removed runtimes’ VM data automatically. |
| mackup restore | `mackup restore --force` (new machines only, never during activation) |
| Setapp apps | install the eight listed in `~/.setapp/bundle` |
| 1Password SSH signing | The agent must be reachable at `~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock`. If commits fail with `1Password: failed to fill whole buffer`, `SSH_AUTH_SOCK` is unset or stale in that shell. |

Topgrade has been removed. `just switch` owns Nix and Homebrew package updates; the Homebrew executable itself is pinned by nix-homebrew; `just backup` runs Mackup explicitly. mise owns project runtime versions and the remaining nonduplicated tools; global language servers formerly installed by mise are declared in `home/modules/packages.nix` on Darwin. Existing installed mise tools have not been pruned.

**Homebrew bootstrap/adoption and taps:** `nix-homebrew.darwinModules.nix-homebrew` installs the arm64 `/opt/homebrew` prefix for the configured username before nix-darwin's bundle step. Auto-migration replaces the tracked official Git implementation and Git metadata while retaining installed packages and state. Before the upstream setup links the immutable tap tree, the dedicated migration helper moves any real `Library/Taps` directory intact to a unique `Library/Taps.pre-nix-*/Taps` backup, leaving it available for recovery. A non-Nix symlink is refused. Preview is read-only. `nix/activation/check-homebrew-prefix.sh` refuses symlinks, partial/nonstandard or dirty tracked repositories and tracked package data, both during preview and before activation. Keep `mutableTaps = false`, no Rosetta, no additional broad trust declarations or shell hooks. All source taps are non-flake inputs; `homebrew.taps` is derived from the same authoritative map (canonical short names). Third-party casks keep fully qualified package-level trust. `brew-src` is upstream nix-homebrew's supported version pin; code updates follow the flake lock rather than mutable self-update, while formula/cask upgrades resolve against the locked tap sources; `homebrew.onActivation.autoUpdate = false` avoids mutable brew updates and `upgrade = true` retains application upgrades. The lockfile CI validates every declared cask/formula in its pin and runs real pinned Brew metadata lookup in a disposable prefix on Apple Silicon. Do not activate real apps in CI. Adoption may select a different Brew implementation version. Nix generation rollback does not reconstruct the previous unmanaged Git checkout or restore the old mutable tap directory automatically.
