# Setup and recovery

[Back to the README](../README.md)

## Getting started

Install Nix with flakes enabled and Git. On macOS, install the Xcode Command Line Tools (`xcode-select --install`) if needed. Homebrew is installed automatically by nix-homebrew.

```sh
git clone https://github.com/SolidRhino/dotfiles.git
cd dotfiles
nix develop
```

Choose one:

**New configuration**

```sh
nix run --no-update-lock-file .#dotfiles -- init
```

Alternatively, open `just tui` and choose **Configuration → Initialize personal configuration**. The manager creates a new private draft (mode `0600`) outside Git and prints its location; it never replaces an existing file or activates the system.

Open that file in any local text editor (the initial draft does not require Nixvim). Review the username and hostname, enter your Git name and email, optionally supply a public SSH signing key, and review the SSH aliases and app inventories. macOS starts with the required Setapp and VS Code casks; Linux starts with empty explicit inventories. Change the profile from `example` to `personal` only after completing your configuration. Keep the file owner-only: `chmod 600 ~/.config/nix-dotfiles/personal.json` (adjust for a custom path). The build and preview commands validate the file before it enters the Nix store.

**Restore an existing configuration**

Open `just tui` (or `nix run --no-update-lock-file .#dotfiles`), import your recovery key and restore the encrypted backup.

Then review and activate:

```sh
just check
just build
just diff
just switch
```

Always review the preview before switching. Linux displays a fresh preview of the selected source and requires an interactive confirmation, even when a matching saved preview exists. macOS activates nix-darwin and Home Manager together; non-NixOS Linux activates standalone Home Manager. On NixOS, this repository's switch is refused: use your separate host flake instead.

## Personal configuration and recovery

`identity.json` is fictitious data for public CI. Your own `personal.json` lives **outside Git**, normally at `~/.config/nix-dotfiles/personal.json` (mode `0600`). Override its location with `DOTFILES_PERSONAL_FILE`. The Mac username and hostname must match the machine. On Linux, keep the explicit `homebrew` inventory fields (`casks`, `setappApps`, and `masApps`); they may be empty (two arrays and an object). A Mac-to-Linux restore preserves the Mac app inventory. A Linux-only backup does not satisfy the Mac application requirements: review or add the required VS Code and Setapp casks before using it on macOS.

Only non-secret identity and app choices belong in this file. Never store passwords, API tokens or private keys in it: the local Nix store is readable by other local users. Do not upload personal builds to public caches. Use a password manager or a runtime secret manager for actual secrets.

To back up or recover personal configuration, use **Backup & Recovery** in the TUI:

1. Generate an age key, or import an existing recovery key. Keep the private key in your password manager and an independent offline copy.
2. Encrypt personal configuration using a neutral backup label. The entire JSON is encrypted with SOPS and verified before writing `personal/<label>.json.enc`.
3. Review the Git changes and commit only the encrypted file. Verify it after editing your configuration. Verification checks the decrypted configuration against the same strict schema and current machine identity used for restoration without rebinding, even if the local file is absent. If the local file exists, it must also be valid before comparison. Neither file is changed.
4. On another machine, clone the repo, import the recovery key and choose **Restore encrypted backup**. Rebind the username and hostname if needed, review the inventory, then preview and switch.

**Age key location:** the manager uses `$SOPS_AGE_KEY_FILE` when explicitly set; otherwise it uses `$XDG_CONFIG_HOME/sops/age/keys.txt`, with `~/.config` as the fallback config directory on both platforms. This remains the same before and after the first Home Manager activation. An older macOS installation may have its key at `~/Library/Application Support/sops/age/keys.txt`. A single existing legacy key is used in place, never migrated or overwritten automatically. If both key files exist at different paths, operations stop rather than guessing; select the intended private key explicitly using `SOPS_AGE_KEY_FILE` after verifying that it can decrypt the backup.

For interactive `sops edit`, Home Manager sets `SOPS_EDITOR` to the pinned Neovim with its configuration and plugins disabled before opening decrypted temporary files. Persistent undo, swap, backup files, ShaDa/history and clipboard integration are disabled; ordinary in-memory undo remains available. `EDITOR` and `VISUAL` still use the full normal editor. This protects the SOPS editor's automatic state, not shell exports, manual saves, terminal scrollback or OS-level backups; previously persisted data is not erased.

The backup uses schema version 1 (legacy unversioned files remain compatible). Restoring never activates the system. JSON fields are encrypted, but backup labels and public recipients are visible; old Git history stays decryptable by previously authorized keys. App data and secrets need their own backups.

For Firefox extension settings, see [Firefox backup and recovery](firefox.md#extension-settings-backup).

## SSH and Git signing

macOS keeps using the 1Password SSH agent and Git signer by default. Ordinary Linux hosts use the SSH agent available through `SSH_AUTH_SOCK` and OpenSSH's `ssh-keygen` for Git signing. If your personal configuration contains a public signing key, commits still require a signature: load the corresponding private key into your Linux agent (for example with `ssh-add`) or use an authorized forwarded agent. A missing key causes the commit to fail, not become unsigned. Keep private keys out of Nix and personal backups.

Linux hosts with the standard 1Password desktop application installed separately may opt in by setting the Home Manager option `dotfiles.ssh.use1PasswordAgent = true;`. This selects `~/.1password/agent.sock` and `/opt/1Password/op-ssh-sign`; enable the app's SSH agent and ensure those paths exist before using the option. The repository does not install 1Password on Linux. For a standalone checkout, put the option in `home/standalone.nix` in a host-specific checkout, or set it in your own Home Manager host module. For an integrated NixOS host, set `home-manager.users.<username>.dotfiles.ssh.use1PasswordAgent = true;` in the private host configuration. These choices do not change the personal JSON schema or require a private signing key in that file.

## NixOS

For NixOS, import the shared module in a separate private host flake; the host defines its own boot, hardware and network configuration. Use non-secret personal data only:

```nix
modules = [
  (inputs.dotfiles.lib.mkNixosModule (builtins.fromJSON (builtins.readFile ./personal.json)))
];
```

Build and preview commands in this checkout target standalone Home Manager on Linux; they are not NixOS system previews. To avoid replacing the integrated Home Manager profile, every Dotfiles Manager activation entry point (TUI, CLI and `just switch`) refuses NixOS hosts. Review, build and switch the NixOS system from the private hardware-aware host flake instead.

See [Rollback](maintenance.md#rollback) for recovering a previous generation.
