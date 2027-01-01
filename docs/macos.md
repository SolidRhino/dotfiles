# macOS applications

[Back to the README](../README.md)

| Apps | Declaration |
| --- | --- |
| Homebrew casks | `homebrew.casks` in local JSON |
| Homebrew formulae | [`modules/darwin/homebrew.nix`](../modules/darwin/homebrew.nix) |
| Mac App Store | `homebrew.masApps` in local JSON |
| Setapp | `homebrew.setappApps` in local JSON |
| VS Code extensions and settings | [`home/modules/vscode.nix`](../home/modules/vscode.nix) |
| Homebrew taps | [`flake.nix`](../flake.nix), `flake.lock` and [`tui/internal/lockgroups/`](../tui/internal/lockgroups/) |

- Homebrew taps are immutable and pinned (`mutableTaps = false`). A clean existing Apple Silicon installation can be adopted; the old mutable tap directory is retained in a backup. No Intel prefix is installed. Third-party packages use package-level trust.
- Native macOS build tools (`uv`, `xcodegen`, `zstd`, `glslang`) are declared in Homebrew for applications that expect the Brew prefix.
- Setapp requires a signed-in account. The [Setapp CLI](https://github.com/maximlevey/setapp-cli) installs missing apps before removing undeclared ones; an empty declared list means remove all. No standalone apps are replaced.
- The official VS Code app uses [nix4vscode](https://github.com/nix-community/nix4vscode) to pin stable extensions for its default local profile. Settings and extension data remain writable. Before modifying extensions, the manager verifies that the installed editor matches the exact pinned version. Preview can still use the existing editor before Homebrew upgrades it. The manager verifies the installed application’s stable product metadata and only reconciles the standard local profile (`~/.vscode/extensions`); plan, apply and doctor refuse portable installations (`code-portable-data` beside the app) and profile overrides (`VSCODE_PORTABLE`, `VSCODE_EXTENSIONS`, `VSCODE_APPDATA`, `VSCODE_DEV`). Unset overrides or use the standard installation, then run `just diff` again. Close VS Code before switching if possible; disable extension sync to avoid drift.
- Firefox ESR is managed by Home Manager, not Homebrew. Read the [Firefox configuration and migration guide](firefox.md) before switching.
- [OrbStack](https://orbstack.dev/) is the Docker provider; Docker CLI, Compose, Buildx and DDEV are from Nix. Open OrbStack once before using DDEV. Project runtimes remain managed by mise (`mise install`).

> **Important:** The manager installs/upgrades Homebrew packages first and then immediately rechecks the approved formula, cask, tap and Mac App Store removal plan. It uses `zap`, which can delete app preferences and support files; any new or unrecognized removal blocks cleanup. A smaller removal plan is safe. Run `just diff` and `just switch` again if the plan changed. Do not run independent Brew commands during switching; Bundle's preview and cleanup are not an atomic transaction. Direct `darwin-rebuild switch` installs/upgrades only, without zap. Setapp and VS Code also remove undeclared entries after successful installation of declared ones. Preview and confirm removals, and back up your data first. Nix rollback does not undo mutable app changes.

If activation succeeds but a later Homebrew, Setapp or VS Code phase fails, the manager reports the system as activated and retains the preview. Inspect the failed phase and any app changes that already happened, then run `just diff` and review the remaining changes before retrying `just switch`. A Nix rollback does not revert those mutable changes.

For unattended switching, explicit removal confirmations are required: `DOTFILES_CONFIRM_ZAP=1`, and when applicable `DOTFILES_CONFIRM_SETAPP_CLEANUP=1` and `DOTFILES_CONFIRM_VSCODE_CLEANUP=1`. Prefer an interactive switch.

## First-time setup

Sign in to Setapp and the Mac App Store before reconciling paid apps. Open OrbStack once to complete its installation before using Docker or DDEV. For GitHub CLI credentials via 1Password, initialize the shell integration with `op plugin init gh` if desired; the Fish configuration sources it when present.

A new macOS user can choose the Nix-managed Fish login shell **after** activation has installed it and registered it in `/etc/shells`:

```sh
chsh -s /run/current-system/sw/bin/fish
```

This changes the login shell for that account. The Homebrew Fish fallback remains declared.
