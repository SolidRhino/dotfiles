# Nix dotfiles

One pinned Nix configuration for Apple Silicon macOS (nix-darwin + Home Manager), standalone Home Manager on x86_64/aarch64 Linux, and the shared NixOS module. Nix supplies the command-line tools (including the custom [Nixvim configuration](https://github.com/SolidRhino/nixvim), [OMP](https://github.com/SolidRhino/omp-nix) and Claude Code); Homebrew supplies GUI apps and the few documented macOS fallbacks.

## First setup

Prerequisites: a working Nix installation with flakes enabled, Git access to this repository, and on macOS, the configured administrator user account plus Apple Command Line Tools (`xcode-select --install` if missing). Homebrew does not need to be preinstalled: nix-homebrew installs its pinned implementation during system activation. Determinate Nix remains responsible for the Nix daemon on macOS. The tracked `identity.json` contains fictitious CI data, not your personal configuration.

```sh
git clone https://github.com/SolidRhino/dotfiles.git
cd dotfiles
nix develop
# Create a non-secret local identity outside Git; never overwrite existing data.
mkdir -p ~/.config/nix-dotfiles
(umask 077; set -C; cat identity.json > ~/.config/nix-dotfiles/personal.json)
# Edit profile to "personal", username/hostname, Git public identity,
# SSH aliases and all app inventories before proceeding.
just check
just build
just diff
just switch
```

On macOS, `just switch` activates both nix-darwin and Home Manager. On non-NixOS Linux it activates the standalone Home Manager configuration for your architecture. The NixOS module is imported into a separate **private** host flake with its own non-secret personal data; the host retains responsibility for boot, disks and networking. Example:

```nix
modules = [
  (inputs.dotfiles.lib.mkNixosModule (builtins.fromJSON (builtins.readFile ./personal.json)))
];
```

The editor comes from the Nixvim flake using the same locked nixpkgs revision. Refine activates only on macOS with the app installed; it is already listed in the Mac's Homebrew casks.

**Before a first switch:** back up any existing dotfiles, review your Homebrew app inventory, and run `just diff`. A fresh, empty `/opt/homebrew` (or absent prefix) is initialized by nix-homebrew. A clean existing official Apple Silicon Homebrew checkout is adopted: nix-homebrew replaces its Git-tracked implementation and Git metadata with Nix-managed code while retaining the Cellar, Caskroom and other installed state. The original mutable tap directory is moved intact to a unique `/opt/homebrew/Library/Taps.pre-nix-*/Taps` backup on first activation; it is not deleted. It may change the executable version to the version pinned by nix-homebrew (see `flake.lock`, node `brew-src`); subsequent executable updates follow the normal flake lockfile workflow. The app/formula inventory and package-level trust remain managed through nix-darwin. All nine taps (official core and cask plus seven third-party taps) are managed by nix-homebrew with `mutableTaps = false` and pinned in `flake.lock`; the generated Brewfile lists those exact taps. Formula and cask upgrades remain enabled but resolve against the locked tap versions; activation does not run `brew update`. The daily lockfile workflow refreshes tap revisions and validates them before publishing. To add or remove a tap, change the input and tap map in `flake.nix`, then update the lock and review `just diff`; imperative `brew tap/untap` is not supported. A partial/nonstandard install or modified tracked files aborts the preview and activation; review them manually before retrying. No Intel/Rosetta prefix is installed. Homebrew cleanup intentionally uses `zap`: removing an app from its declaration can remove the app's preferences and support files. Activation also upgrades Brew/App Store apps; Nix rollback does not roll those changes back. Adoption itself retains installed packages, but does not restore the former unmanaged Homebrew Git checkout on rollback. Set up 1Password SSH/commit signing on a new host if you use it; API credentials and private keys do not belong in Nix configuration. Run `mise install` separately to provision the configured language runtimes. mise remains the runtime manager for project-specific versions; the formerly mise-managed global language servers are pinned by Nix on macOS, so other editors and agents can still find them. The TypeScript compiler (not a language server) stays under mise, as do the other nonduplicate tools. Existing mise installations are not deleted automatically.

## Private configuration and secrets

The public repository builds only the fictitious `identity.json` fixture. It declares `"schemaVersion": 1`; unversioned local JSON and older encrypted backups are treated as version 1. Unsupported versions are rejected before restore, encryption or evaluation. `just check` uses that fixture. `just build`, `just diff`, `just doctor` and `just switch` require a separate `personal.json`, mode 0600, outside the checkout (default: `${XDG_CONFIG_HOME:-$HOME/.config}/nix-dotfiles/personal.json`; override with `DOTFILES_PERSONAL_FILE`). The local source is materialized by combining the locked public source and that JSON in a private temporary directory, then adding it to the **local** Nix store. This preserves the exact preview even when local app choices change, without modifying Git or the public lockfile. The example cannot be activated by these commands. On macOS, the configured username and hostname must match the actual machine.

This separation keeps personal configuration out of GitHub, not out of the local Nix store, which is readable by other local users. Do not put passwords, API tokens, private keys or other secrets in either JSON file. Keep those in 1Password or use a runtime secret manager such as sops-nix with age; never upload personal build outputs or sources to a public binary cache. Keep a private backup of the personal JSON, or use the encrypted backup workflow below. GitHub Actions validates shared modules and the example app list; verify your full local package inventory before switching.

## Dotfiles Manager (Go TUI)

Start the interactive manager from the repository root:

```sh
# Works before the first activation; only Nix and Git are required.
nix run --no-update-lock-file --inputs-from . nixpkgs#just -- tui
# Or, once just is installed:
just tui
```

Navigate with arrow keys or j/k; Enter selects, Esc returns, q quits. The three menus are **Configuration** (identity and app inventory), **Backup & Recovery** (keys and encrypted backups), and **System** (checks, builds, previews, activation and updates). Verify and Restore show a selectable list of existing backup labels; use Enter to choose and Esc to cancel. Restore still requires explicit confirmation, including the selected label. The System menu delegates to the original just recipes, including their immutable preview and removal confirmations. The manager never activates the system or commits/pushes on startup. On Linux the existing recipes target standalone Home Manager, not a NixOS system; a NixOS machine still needs its own host/hardware configuration.

### Encrypted personal backup and recovery

The Backup & Recovery menu manages **non-secret personal configuration** only. The local personal JSON remains the source used by builds. The backup is encrypted as a whole binary blob, so JSON field names, machine identity, SSH aliases and app inventories are not visible in the ciphertext. The neutral backup label and public recipients are visible; use a label such as workstation or server, not a hostname, email or username.

1. Choose **Generate local key** (or **Import recovery key** from an owner-only file or paste one key into the hidden prompt). The key goes into SOPS' normal per-user age identity file, or the path set in SOPS_AGE_KEY_FILE. Existing keys are never overwritten by the manager.
2. Keep the private key in a password manager of your choice and an independent offline recovery copy. Do not copy it to Git or the Nix store.
3. Choose **Encrypt personal configuration**, optionally add additional recovery/device public recipients, and select a neutral backup label. The manager validates the local file, encrypts it with SOPS, decrypts it again to verify an exact round trip, and only then writes personal/<label>.json.enc. New backups include schemaVersion 1 even when the local file is unversioned. The local file is not changed by encryption. Verification reports a schema-normalized match when only version metadata or JSON formatting differs. Restoring legacy backups or saving edits writes the validated current schema. It does not stage or push anything.
4. Review the encrypted file and Git changes before committing the ciphertext. Use **Verify encrypted backup** to check whether the backup still matches the local file after editing.
5. On a replacement machine, clone the repo, run the bootstrap command above, import the recovery key (you can retrieve it on a separate device), then choose **Restore encrypted backup**. If the machine identity changed, explicitly rebind the username and hostname. Review the app inventory and run a preview before switching.

Restores validate the exact same schema as the rebuild script and require permission before replacing a local file. They never activate automatically. Editing uses a disposable, owner-only file and Neovim with swap, persistent undo, backup files and plugins disabled; it does not edit the tracked CI fixture. A restore on a future NixOS machine provides the local identity, not a bootable system definition.

Use a separate key per machine if desired; including a recovery public recipient on each backup allows central recovery. Replacing recipients only changes the new ciphertext. Copies in public Git history cannot be made inaccessible to a previously authorized key; do not use this workflow for actual credentials. SOPS-nix can provision service secrets at activation on a future host. The decrypted identity still enters the local Nix store as before, so never put actual secrets inside it.

## Daily usage

| Command | Purpose |
| --- | --- |
| `just tui` | Interactive dotfiles, personal backups and system management |
| `just check` | Lint and evaluate every supported configuration (no activation) |
| `just build` | Build this machine's configuration without activating |
| `just diff` | Preview the exact locked source and list Homebrew, Setapp and VS Code changes |
| `just doctor` | Read-only prerequisite, clean Fish startup, Setapp and VS Code checks |
| `just backup` | Explicit Mackup backup (macOS only) |
| `just switch` | Activate this machine's configuration |
| `just inputs` | Show locked input revisions |
| `just update` | Refresh the lockfile locally; review and commit it |
| `just clean` | Remove old generations, keeping five |

Build and diff try a safe Git fast-forward first; a dirty or divergent checkout stays local. `just diff` records the immutable source it evaluated in the Git metadata directory. `just switch` does not fetch again when a preview exists, and refuses to proceed if the local tracked source changed; re-run `just diff` to review the new source. Without a preview it syncs once and previews the same snapshot used for activation. On macOS it displays a read-only Homebrew cleanup report, tap migration plan, and Setapp and VS Code changes again immediately before switching, or explains that Homebrew will be installed when the prefix is empty. `zap` remains enabled. The interactive macOS activation asks for confirmation before invoking nh; an intentionally unattended activation requires `DOTFILES_CONFIRM_ZAP=1 just switch` (see Setapp below for an additional removal confirmation). Preview closes stdin and captures the Brew output, so Brew cannot ask or perform cleanup. Nix does not update the lockfile during build or activation. Untracked files are not included in the flake; stage new shared config files first. Never stage plaintext personal data or credentials in the repository. Only the verified SOPS ciphertext belongs under personal/.

The scheduled GitHub Actions workflow updates one related group at a time in the same `flake.lock`: foundation (nixpkgs, Home Manager, nix-darwin, Nixvim), Homebrew (implementation, taps, nix4vscode), OMP, and Claude Code. Each scheduled group runs daily, and manual dispatch can select a group or the full update. Each changed candidate still requires lint/evaluation, all three native builds and their exact-tree attestations before publication. A failure in one update group does not block independent groups from being tried against the last validated main. No-op candidates skip builds; failed, cancelled or unavailable runners leave main unchanged. CI checks pinned tap contents and uses isolated Fish, tmux, Git, OMP, Nixvim and VS Code tests, not machine activation. Group-specific `flake-lock` issues are resolved only by validation of their group; legacy all-input issues require a successful full update. GitHub Actions dependencies are pinned to immutable commit SHAs with readable release annotations and updated by weekly Dependabot PRs.

## Docker and DDEV (macOS)

The Docker client, Buildx, Compose and DDEV remain in Nix. [OrbStack](https://orbstack.dev/) is the single Docker provider, installed through the locked Homebrew cask. Colima, Podman and Apple Container are no longer declared. Open OrbStack once to finish setup, then check `docker context ls` and `docker info` before starting DDEV; see [DDEV's provider documentation](https://docs.ddev.com/en/stable/users/install/docker-installation/). OrbStack is free for personal use; commercial use requires a license. A switch removes undeclared Nix tools from the active profile, but does not delete existing VM disks, images, databases or volumes or migrate them into OrbStack. Back up or export any needed project data before changing provider.

## Setapp apps (macOS)

Setapp app names are declared in `homebrew.setappApps` in the local personal JSON; Home Manager generates the historical `~/.setapp/bundle` list from this single source. This is a local Nix option, not a native Brewfile entry type. Add or remove names in the local JSON list, and use `just diff` and `just switch` as usual. An explicit empty list means all installed Setapp apps are unwanted. A missing or malformed declaration fails closed.

- Setapp itself is already a Homebrew cask; its account and membership remain your responsibility. If Setapp is not installed or has not initialized its signed-in local catalogue yet, the app sync skips; open Setapp and sign in, then run `just switch` again.
- The [unofficial Setapp CLI](https://github.com/maximlevey/setapp-cli) comes from the pinned `maximlevey/tap` formula. With Setapp 3.53+ its current release temporarily runs an older, signature-checked Setapp agent for install/remove requests. The formula includes the roughly 110 MB archive; this is an upstream compatibility workaround, not an official Setapp API.
- Preview reads only Setapp app directories, not the general Applications directory; switch applies the exact displayed changes as your user **after** successful nix-darwin/Home Manager activation. It installs missing apps first and only then uninstalls undeclared ones. If an install fails or the app inventory changes, it stops rather than performing unexpected removals. Standalone app versions are not replaced.
- An unattended switch that includes Setapp removals requires both `DOTFILES_CONFIRM_ZAP=1` and `DOTFILES_CONFIRM_SETAPP_CLEANUP=1`. Interactive switch uses a single confirmation covering both.
- If the Setapp part fails, the system generation may already be active. Read the error, run `just diff` again and fix any catalog/app-name discrepancy before retrying. Nix rollback does not restore uninstalled Setapp apps or their data.

A read-only inventory can also be obtained with `setapp-cli bundle dump --list` after the CLI has been installed and Setapp is signed in. App names must correspond to Setapp's catalogue and installed bundles. CI uses a mocked CLI and isolated app directories, not your actual account.

## VS Code (macOS)

The official signed Visual Studio Code app remains a Homebrew cask; no second editor is installed by Nix. The 47 extensions are declared by ID in `home/modules/vscode.nix`. [nix4vscode](https://github.com/nix-community/nix4vscode) selects stable Marketplace versions compatible with the current Apple Silicon cask in the locked Homebrew tap, and the same flake lock pins their VSIX hashes. The manifest in `~/.config/vscode/nix4vscode-extensions.json` references the Nix-store archives.

Home Manager merges declared settings into the existing writable VS Code settings file; telemetry and independent app/extension auto-updates are disabled; the locked Homebrew tap and nix4vscode own updates. The current theme, editor preferences and five keybindings have been declared. Home Manager backs up the original keybinding file on first activation; remaining settings, snippets, MCP config, extension state and logins remain local. If Settings Sync also syncs extensions, turn off that category to avoid drift. The official VS Code CLI installs the exact VSIX files into the normal mutable extension directory after successful `just switch`, rather than linking read-only Nix packages (C# Dev Kit needs write access). No settings or extension directories are wiped. This manages the default local profile, not remote servers or other profiles.

Close VS Code before switching if possible. `just diff` and `just switch` show installs, updates/downgrades and removals. All declared versions must be present before undeclared extensions are removed; changes to the previewed inventory abort reconciliation. A noninteractive removal requires `DOTFILES_CONFIRM_VSCODE_CLEANUP=1` in addition to the existing Homebrew and applicable Setapp flags. Edit the ID list to add/remove extensions, including their required dependencies and pack members; CI verifies the pinned archives and runs the official signed Apple Silicon VS Code CLI against an isolated writable profile. It checks installation of the exact versions, not extension activation, Microsoft/DEVSENSE account authentication, or access to your personal profile. If a reconciliation fails, the system generation may already be active; re-run `just diff` after inspecting the error. A Nix generation rollback alone does not roll back these mutable extension installations.

## Rollback

For a known-good prior source revision, check out that revision and use the explicit platform command instead of `just switch` (which can sync when there is no preview):

```sh
# macOS: previous system generation
sudo darwin-rebuild --rollback

# Linux standalone Home Manager: inspect generations and activate the chosen one
home-manager generations
# Run the activate script at the chosen generation's store path.
```

On NixOS use the host's own generation/rollback workflow. Keep enough generations to recover and remember that a Nix rollback does not undo Homebrew, App Store, Setapp, or other mutable application data. A rollback to a generation before nix-homebrew adoption does not reconstruct the old Homebrew Git checkout. Tap definitions roll back with Nix-managed generations; the old mutable tap directory remains in its backup and is not restored automatically. Keep the Nix-managed generation or arrange a separate manual implementation migration if needed.

## Layout

- `flake.nix`, `flake.lock`: inputs, platforms, system and home configurations.
- `identity.json`: public CI fixture. `~/.config/nix-dotfiles/personal.json`: real, local non-secret identity and app inventories.
- `hosts/darwin.nix`: Mac-specific system settings.
- `hosts/homebrew.nix`: nix-homebrew installation, Homebrew, Mac App Store and Setapp inventory, and activation policy.
- `nix/dev-tools.nix`: shared development tool list.
- `scripts/`: exact lockfile rebuild, read-only diagnostics and isolated runtime tests.
- `hosts/setapp.nix`: Setapp option and generated Home Manager bundle (inventory is in the local personal JSON).
- `home/modules/`: shared user tooling, platform-gated where needed.
- `modules/nixos.nix`: reusable NixOS user/Home Manager integration.
- `justfile`: development, review and activation commands.
