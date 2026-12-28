# Nix dotfiles

Declarative system and user configuration for Apple Silicon macOS and Linux, managed with Nix.

- **macOS:** nix-darwin, Home Manager and pinned Homebrew taps.
- **Linux:** standalone Home Manager for x86_64 and aarch64, plus a reusable NixOS module.
- **Tools:** [Nixvim](https://github.com/SolidRhino/nixvim), [OMP](https://github.com/SolidRhino/omp-nix), Claude Code, Fish and development tools.
- **Apps:** Homebrew, Mac App Store, Setapp and VS Code extensions.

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
mkdir -p ~/.config/nix-dotfiles
bash -c 'umask 077; set -C; cat identity.json > ~/.config/nix-dotfiles/personal.json'
```

Edit the local file: set the profile to `personal`, update your username, hostname, Git identity, SSH aliases and app inventory. The command above refuses to overwrite an existing file.

**Restore an existing configuration**

Open `just tui` (or use the bootstrap command below), import your recovery key and restore the encrypted backup.

Then review and activate:

```sh
just check
just build
just diff
just switch
```

Always review the preview before switching. macOS activates nix-darwin and Home Manager together; Linux activates standalone Home Manager.

## Dotfiles Manager

Open the interactive manager from the checkout:

```sh
just tui
```

The same Nix-packaged Go executable also offers direct commands. No separate installation is needed:

```sh
nix run --no-update-lock-file .#dotfiles -- doctor
nix run --no-update-lock-file .#dotfiles -- inputs
just -- dotfiles --help
```

Use `just tui` or `nix run --no-update-lock-file .#dotfiles` to open the three menus:

- **Configuration:** view or edit your local identity and app inventory.
- **Backup & Recovery:** generate or import an age key, encrypt, verify or restore a backup.
- **System:** sync, check, build, preview, switch, diagnose and update.

The manager uses a responsive menu, contextual command hints and terminal-only status colors. Set `NO_COLOR=1` to disable colors. Redirected and CI output remains plain.

For a direct backup operation, use e.g. `nix run --no-update-lock-file .#dotfiles -- verify --backup macbook` (replace the label with your backup's label). The CLI and TUI share the same Go command handling and guarded Git synchronization. Rebuild, Setapp and VS Code reconciliation, and Firefox profile diagnostics live in the Go manager. The rebuild still uses the exact locked source for every app operation. The same Go validator handles private configuration and encrypted recovery, and the same manager checks lock-update scopes. Homebrew activation, private source bootstrap, and other small Nix/system helpers remain separate; `just doctor` and `just update` still work as bootstrap commands if Nix or the lockfile is broken.

Use arrow keys (or `j`/`k`), Enter to select, Esc to go back and `q` to quit. Starting the manager never activates the system or commits changes.

## Daily commands

| Command | Purpose |
| --- | --- |
| `just tui` | Open Dotfiles Manager |
| `just dotfiles <command>` | Run a manager command directly |
| `just sync` | Safely fast-forward the checkout |
| `just check` | Lint and evaluate supported configurations |
| `just build` | Build without activating |
| `just diff` | Preview system and app changes |
| `just switch` | Activate the reviewed configuration |
| `just doctor` | Read-only diagnostics |
| `just backup` | Back up app preferences with Mackup (macOS) |
| `just inputs` | Show locked inputs |
| `just update` | Update the lockfile locally |
| `just clean` | Collect old generations, keeping five |

Build and preview try a safe Git fast-forward; dirty or divergent checkouts stay local. The switch uses the exact previewed source and requires a fresh preview if tracked configuration changes. Nix does not update the lockfile during build or activation.

## Personal configuration and recovery

`identity.json` is fictitious data for public CI. Your own `personal.json` lives **outside Git**, normally at `~/.config/nix-dotfiles/personal.json` (mode `0600`). Override its location with `DOTFILES_PERSONAL_FILE`. The Mac username and hostname must match the machine.

Only non-secret identity and app choices belong in this file. Never store passwords, API tokens or private keys in it: the local Nix store is readable by other local users. Do not upload personal builds to public caches. Use a password manager or a runtime secret manager for actual secrets.

To back up or recover personal configuration, use **Backup & Recovery** in the TUI:

1. Generate an age key, or import an existing recovery key. Keep the private key in your password manager and an independent offline copy.
2. Encrypt personal configuration using a neutral backup label. The entire JSON is encrypted with SOPS and verified before writing `personal/<label>.json.enc`.
3. Review the Git changes and commit only the encrypted file. Verify it after editing your configuration.
4. On another machine, clone the repo, import the recovery key and choose **Restore encrypted backup**. Rebind the username and hostname if needed, review the inventory, then preview and switch.

The backup uses schema version 1 (legacy unversioned files remain compatible). Restoring never activates the system. JSON fields are encrypted, but backup labels and public recipients are visible; old Git history stays decryptable by previously authorized keys. App data and secrets need their own backups.

For SponsorBlock and DeArrow, use each extension's **Import/Export All Options → Save to file** (optionally **All Other Data** too). For uBlock Origin, optionally use **Settings → Back up to file**. Keep those exports outside Git and make them owner-only with `chmod 600`. Select **Back up Firefox add-on settings** in the TUI to encrypt the exports using your existing age key; commit only `personal/firefox/addons.json.enc`. On a new Mac, restore the age key and personal configuration, activate Firefox and use **Restore Firefox add-on settings**. Import each restored export in its corresponding add-on via **Load from file**, then remove the restored plaintext files. Firefox installs the add-ons automatically. Public uBlock Origin filter lists are declarative, including the stock lists, LibreWolf's privacy additions and the Dutch regional list. Firefox reapplies those lists on restart; custom rules and trusted sites remain editable. An optional full uBlock backup restores private settings through **Settings → Restore from file**; if a private list should also be enforced, do not add its URL to the public policy. SponsorBlock and DeArrow require manual import for full preferences. Other installed add-ons have no supported personal-settings policy: DeArrow's managed license key and 1Password's enterprise controls are not substitutes for a private backup or account sync. No internal browser databases are modified. Private IDs and license data never enter `personal.json`, the Nix store or public Git history in plaintext.

## Managing apps on macOS

| Apps | Declaration |
| --- | --- |
| Homebrew casks | `homebrew.casks` in local JSON |
| Mac App Store | `homebrew.masApps` in local JSON |
| Setapp | `homebrew.setappApps` in local JSON |
| VS Code extensions and settings | [`home/modules/vscode.nix`](home/modules/vscode.nix) |
| Homebrew taps | [`flake.nix`](flake.nix), `flake.lock` and [`tui/internal/lockgroups/`](tui/internal/lockgroups/) |

- Homebrew taps are immutable and pinned (`mutableTaps = false`). A clean existing Apple Silicon installation can be adopted; the old mutable tap directory is retained in a backup. No Intel prefix is installed. Third-party packages use package-level trust.
- Setapp requires a signed-in account. The [Setapp CLI](https://github.com/maximlevey/setapp-cli) installs missing apps before removing undeclared ones; an empty declared list means remove all. No standalone apps are replaced.
- The official VS Code app uses [nix4vscode](https://github.com/nix-community/nix4vscode) to pin stable extensions for its default local profile. Settings and extension data remain writable. Close VS Code before switching if possible; disable extension sync to avoid drift.
- Firefox ESR on macOS uses the [signed binary overlay](https://github.com/bandithedoge/nixpkgs-firefox-darwin), Home Manager and the matching [Betterfox ESR](https://github.com/yokoffing/Betterfox/tree/esr153) profile. The lockfile pins both inputs; their own daily Firefox update group (03:17 UTC) rejects mismatched ESR major versions independently of Homebrew updates. Install and refresh using `just switch` (review `just diff` first). uBlock Origin, 1Password, Adaptive Tab Bar Color, SponsorBlock, Consent-O-Matic, DeArrow, Refine and Free Game Claimer are declared via Firefox policies and kept compatible by Firefox's add-on updater. Public uBlock filter lists are managed by policy; other add-on state remains writable. Refine requires its macOS companion for local grammar checking; Free Game Claimer can claim games using signed-in accounts; see the setup checklist below. Existing Firefox users must back up their profile and migrate any Homebrew cask **without zap** before switching. Do not stay on an unsupported ESR if a new Betterfox branch is not yet available; review the update failure and migrate deliberately.
- **Free Game Claimer setup:** after installation, sign in to Steam, Epic Games and GOG. In the extension popup, enable Auto-claim, disable List only and notifications, and check every day at any time. Enable Steam (Skip games off), Epic Games (100%-off sales and iOS games on; Android games and Fab assets off), and GOG. Leave IndieGala and Prime Gaming disabled. These options require one-time manual setup: the extension does not currently support managed settings or settings import/export. No account data or browser storage is copied.
- On GitHub-hosted macOS runners, CI launches the signed Firefox app headlessly with a disposable profile and the generated native policies. It checks active policies and policy errors, enforced privacy preferences, Startpage in normal and private windows, and the active Dutch locale. It never uses a personal browser profile or runs on a self-hosted runner.
- Firefox locks built-in AI features off except local translations, and excludes Dutch and English from automatic translation offers. The extension allowlist blocks undeclared profile add-ons; Firefox may uninstall them when applied. Back up or declare any additional add-ons before switching. 1Password and uBlock Origin cannot be disabled or uninstalled through Firefox; other declared extensions remain individually disableable.
- Firefox uses a Dutch interface by default (English fallback), with the official Dutch language pack selected for the exact pinned ESR release. Restart Firefox after activation to apply the language.
- Firefox adds Startpage.com as the default search engine in normal and private windows, without referral parameters. Google, Bing, Perplexity, both English and Dutch Wikipedia, and the redundant regional Startpage entry are hidden; other search engines remain available. No extra search extension is needed.
- The bookmarks toolbar is hidden by default. Firefox's native password manager, address and payment-method autofill are disabled in favor of 1Password; existing saved data is not deleted. The Dutch OpenTaal dictionary is installed alongside the bundled English (US) dictionary, and spelling is enabled with both as fallback languages. Select both under Languages in a text field's context menu if a website chooses only one. The macOS CI verifies all declared AMO downloads against release hashes, add-on IDs and ESR compatibility, checks the Dutch dictionary files, and verifies the exact Mozilla language-pack release checksum. Firefox verifies signatures at installation. Recent-search and search-engine suggestions in the address bar are disabled; bookmarks and open-tab suggestions are unchanged.
- `just doctor` checks the installed Firefox version, macOS policy preferences, the managed profile registry, and saved language and declared add-on status without launching Firefox or displaying private profile data. Use `about:policies` and `about:addons` for current browser state.
- Firefox uses a Home Manager launch agent to set `MOZ_LEGACY_PROFILES=1` for the official signed app so it does not attempt to modify the read-only profile registry. If Firefox reports that the profile cannot be loaded, quit it, run `launchctl setenv MOZ_LEGACY_PROFILES 1` as your normal user, and reopen it. Do not delete the profile.
- Firefox telemetry, studies, first-run onboarding and automatic crash submission are disabled by policy. Firefox Relay email mask suggestions are disabled and cannot be re-enabled in Firefox while this policy is active. To also suppress the Terms of Use and Privacy Notice, set `"firefox": { "skipTermsOfUse": true }` in your local `personal.json` **only after accepting** Mozilla's [Terms of Use](https://www.mozilla.org/about/legal/terms/firefox/) and [Privacy Notice](https://www.mozilla.org/privacy/firefox/). The public example and existing backups without this field leave consent disabled. Save an encrypted backup after editing, and preview before switching.
- If migrating an existing Firefox profile, quit Firefox first. For any installed Homebrew Firefox cask, remove it from the declaration and uninstall it **without** `--zap`. Before activating, back up the entire profile and explicitly approve replacing the registry and managed `user.js`:

  ```bash
  bash -c 'set -e; backup=$(mktemp -d "$HOME/Firefox-profile-backup.XXXXXX"); ditto "$HOME/Library/Application Support/Firefox" "$backup/Firefox"; mkdir -p "$HOME/.config/dotfiles"; touch "$HOME/.config/dotfiles/firefox-profile-migration-approved"; printf "Profile backup: %s\n" "$backup"'
  ```

  Home Manager consumes the local approval after linking its files. The backup preserves existing profiles and data; nothing automatically imports an old profile into the managed `default` profile. Fresh installs and links from the previous Home Manager generation need no approval.
- [OrbStack](https://orbstack.dev/) is the Docker provider; Docker CLI, Compose, Buildx and DDEV are from Nix. Open OrbStack once before using DDEV. Project runtimes remain managed by mise (`mise install`).

> **Important:** Homebrew cleanup uses `zap`, which can delete app preferences and support files. Setapp and VS Code also remove undeclared entries after successful installation of declared ones. Preview and confirm removals, and back up your data first. Nix rollback does not undo mutable app changes.

For unattended switching, explicit removal confirmations are required: `DOTFILES_CONFIRM_ZAP=1`, and when applicable `DOTFILES_CONFIRM_SETAPP_CLEANUP=1` and `DOTFILES_CONFIRM_VSCODE_CLEANUP=1`. Prefer an interactive switch.

## Updates and CI

GitHub Actions refreshes the foundation, Firefox, Homebrew, OMP and Claude Code input groups independently. Unchanged groups skip the native build matrix. A changed lockfile is published only after all three native builds validate the exact candidate. If validation fails, the last published lockfile stays in place. Dependabot updates Go modules and GitHub Actions.

To update locally, run `just update`, review the lockfile and preview before activation. Do not commit unrelated local updates by accident.

## NixOS and rollback

For NixOS, import the shared module in a separate private host flake; the host defines its own boot, hardware and network configuration. Use non-secret personal data only:

```nix
modules = [
  (inputs.dotfiles.lib.mkNixosModule (builtins.fromJSON (builtins.readFile ./personal.json)))
];
```

Rollback on macOS: `sudo darwin-rebuild --rollback`. On Linux, use `home-manager generations` and the selected generation's `activate` script. NixOS uses its own host rollback. Mutable apps and data (including previously uninstalled apps) are not restored by a Nix generation rollback.

## Repository layout

- [`flake.nix`](flake.nix), `flake.lock` and [`flake/`](flake/): pinned inputs, platforms and flake-parts outputs.
- [`hosts/`](hosts/): per-machine macOS system configuration.
- [`home/modules/`](home/modules/): shared user configuration.
- [`modules/`](modules/): reusable NixOS and macOS system modules; [`modules/darwin/`](modules/darwin/) manages Homebrew and Setapp.
- [`nix/`](nix/): packaged manager and shared Nix checks. [`nix/activation/`](nix/activation/) contains independent Homebrew and Firefox activation guards.
- [`tui/`](tui/): the shared Go CLI, TUI and tested internal management packages.
- [`scripts/`](scripts/): two independent bootstrap helpers (doctor and personal source materialization). [`justfile`](justfile): familiar commands.
- [`tests/`](tests/): isolated regression fixtures and native smoke tests.
