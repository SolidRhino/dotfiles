# Nix dotfiles

Reproducible configuration for Apple Silicon macOS and Linux, managed with Nix.

- **macOS:** nix-darwin, Home Manager, pinned Homebrew taps, Setapp and managed VS Code/Firefox settings.
- **Linux:** standalone Home Manager for x86_64 and aarch64, plus a reusable NixOS module.
- **Development:** [Nixvim](https://github.com/SolidRhino/nixvim), [OMP](https://github.com/can1357/oh-my-pi#nix), Claude Code, Fish and mise.

## Getting started

Install Nix with flakes enabled and Git. On macOS, install the Xcode Command Line Tools if needed.

```sh
git clone https://github.com/SolidRhino/dotfiles.git
cd dotfiles
nix develop
```

Create a new private configuration draft (`nix run --no-update-lock-file .#dotfiles -- init`) or restore an encrypted backup using `just tui`. Follow the [setup guide](docs/setup.md) for both paths.

```sh
just check
just build
just diff
just switch
```

Review the preview before switching. Homebrew is installed automatically on macOS. Removing apps from the declaration can remove their data; back up first.

## Daily commands

| Command | Purpose |
| --- | --- |
| `just tui` | Interactive manager |
| `just sync` | Safe fast-forward |
| `just check` | Lint and evaluate |
| `just smoke` | Native smoke tests without activation |
| `just build` | Build without activating |
| `just diff` | Preview changes |
| `just switch` | Activate the reviewed configuration |
| `just doctor` | Diagnose the installed configuration |
| `just inputs` | Inspect locked dependencies |

Run `just` for all commands. You can also use `just -- dotfiles --help` or `nix run --no-update-lock-file .#dotfiles -- --help`.

## Personal data

The tracked `identity.json` is a fictitious CI fixture. Your real configuration is kept outside Git, with encrypted SOPS/age backups. Keep credentials out of both JSON and the Nix store. Never upload personal builds to public binary caches.

## Documentation

- [Installation, personal configuration and recovery](docs/setup.md)
- [macOS applications and cleanup](docs/macos.md)
- [Firefox ESR, privacy settings and add-ons](docs/firefox.md)
- [Declarative Firefox add-on settings](docs/firefox-extension-settings.md)
- [Local prompt library](docs/prompts.md)
- [Maintenance, CI, commands and rollback](docs/maintenance.md)
- [Repository guidelines for contributors and agents](AGENTS.md)

GitHub Actions refreshes pinned input groups independently and publishes only fully validated lockfiles. Local pre-commit hooks and lightweight CI scan for accidental credentials.
