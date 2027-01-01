# Maintenance and development

[Back to the README](../README.md)

## Daily commands

| Command | Purpose |
| --- | --- |
| `just tui` | Open Dotfiles Manager |
| `just dotfiles <command>` | Run a manager command directly |
| `just sync` | Safely fast-forward the checkout; report success or non-zero when skipped/failed |
| `just check` | Lint and evaluate supported configurations |
| `just smoke` | Build and smoke-test the public fixture on the native platform |
| `just tui-test` | Run Go and recovery regression tests |
| `just build` | Build without activating |
| `just diff` | Preview system and app changes |
| `just switch` | Activate the reviewed configuration |
| `just doctor` | Read-only diagnostics |
| `just backup` | Back up allowlisted app preferences with Mackup (macOS) |
| `just backup-test` | Audit the Mackup policy; exercise backup with a disposable HOME on macOS |
| `just inputs` | Show locked inputs |
| `just update` | Update the lockfile locally |
| `just clean` | Collect old generations, keeping five |

Build and preview try a safe Git fast-forward; dirty or divergent checkouts stay local. The switch uses the exact previewed source and requires a fresh preview if tracked configuration changes. Nix does not update the lockfile during build or activation. On NixOS, the CLI, TUI and Just wrapper refuse standalone Home Manager activation. Build and preview in this checkout still target standalone Home Manager, not the NixOS system; use the separate private host flake for system changes.

## tmux configuration shortcut

`Ctrl-a e` opens `home/modules/tmux.nix` from the writable checkout, defaulting to `~/Code/dotfiles`. If the checkout lives elsewhere, set its absolute path in the current tmux server with `tmux set-environment -g DOTFILES_DIR /path/to/dotfiles`, or export `DOTFILES_DIR` before starting tmux. A missing file displays a reminder instead of opening a new file.

## Native smoke tests

Run `just smoke` on a clean public checkout to build the fixture for the current platform, run isolated regressions, and smoke-test the generated Home Manager configuration and Nixvim. On macOS it also checks pinned Brew inventory, an isolated VS Code extension profile and signed Firefox/AMO metadata. It builds and downloads into the Nix store and temporary directories, requires no sudo, and never activates the system or runs real app cleanup. Local Nixvim simulates the absence of the optional Refine app only within the isolated test process.

`just check` remains a separate lint and all-platform evaluation step. Linux native builds require a Linux environment; the live Firefox policy test runs only on disposable GitHub-hosted macOS runners. Native CI remains the gate for automated lock publication.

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

- **Configuration:** initialize a new private draft, or view and edit your local identity and app inventory.
- **Backup & Recovery:** generate or import an age key, encrypt, verify or restore a backup.
- **System:** sync, check, build, preview, switch, diagnose and update.

The manager uses a responsive menu, contextual command hints and terminal-only status colors. Set `NO_COLOR=1` to disable colors. Redirected and CI output remains plain.

For a direct backup operation, use e.g. `nix run --no-update-lock-file .#dotfiles -- verify --backup macbook` (replace the label with your backup's label). The CLI and TUI share the same Go command handling and guarded Git synchronization. Rebuild, Setapp and VS Code reconciliation, and Firefox profile diagnostics live in the Go manager. The rebuild still uses the exact locked source for every app operation. The same Go validator handles private configuration and encrypted recovery, and the same manager checks lock-update scopes. Homebrew install-only activation (the manager handles guarded cleanup), private source bootstrap, and other small Nix/system helpers remain separate; `just doctor` checks prerequisites before evaluating the flake; `just update` is the lockfile repair entry point.

Use arrow keys (or `j`/`k`), Enter to select, Esc to go back and `q` to quit. Starting the manager never activates the system or commits changes.

## App preference backups (macOS)

`just backup` uses Mackup in copy mode with a **non-empty allowlist** and repository-owned application definitions under [`home/mackup/`](../home/mackup/). The only backed-up files are macOS keyboard bindings and shortcut preferences, Rectangle's window-management preference plist, and selected IntelliJ IDEA editor appearance, color scheme and keymap-selection XML files for the two declared IDE versions. Review each new path individually before adding it. Do not select entire application support, configuration or credential directories. Developer tools, browser profiles, secrets, and broad IDE settings are intentionally excluded; use the existing encrypted recovery workflow, app sync where appropriate, or the password manager for those data. Individual preference files are copied as-is, not scrubbed or encrypted by Mackup, so never put credentials into an allowlisted file.

The new backup destination is `Mackup-Preferences` in iCloud Drive. The old `Mackup` directory may contain sensitive files from earlier backups: the new policy does not inspect, migrate or remove it. Do not use the old backup for automatic restore; review it separately before deciding whether to remove it, and rotate any credentials that may have been exposed. On a replacement Mac, first activate the reviewed dotfiles policy, then restore only the explicitly allowlisted preference files from the new destination. A named-application command such as `mackup backup codex` bypasses Mackup's allowlist, so use `just backup` rather than the raw command. The wrapper refuses a missing or stale activated policy, altered application definitions and non-regular preference files, and symlinks or non-directory ancestors anywhere below HOME in each source or destination path, including the iCloud backup root. A nonstandard symlinked iCloud location is refused rather than silently redirected. `just backup-test` verifies the policy and, on macOS, invokes the actual backup command against a disposable HOME and local synthetic iCloud directory; it cannot access real app preferences or backup contents.

## Privacy checks

Enter the pinned development shell using `nix develop` (or direnv) from a clean public checkout before staging changes. The declarative `git-hooks.nix` configuration installs the Gitleaks and public-fixture pre-commit hooks. Commit normally; staged checks use the installed tools and do not need to evaluate the flake again.

```sh
privacy-scan staged   # check the Git index before committing
privacy-scan history  # scan committed Git history reachable from HEAD
```

A separate lightweight GitHub Actions workflow scans committed changes, including documentation-only pushes and PRs. The lockfile updater also scans its staged candidate with the scanner built from the trusted base before uploading or publishing it; automated token pushes do not trigger a new privacy workflow. Scanner output is protected from leaking credentials; the existing fixture and ciphertext validation remain in place. GitHub Secret Protection and Push Protection are also enabled. These safeguards cannot reliably identify all personal information, so inspect the staged diff yourself. Never add plaintext private data just to test the scanner; use disposable synthetic fixtures.

## Updates and CI

GitHub Actions refreshes three independent input groups twice daily (UTC): foundation at 00:17 and 12:17, Firefox ESR and Betterfox at 03:17 and 15:17, and apps (Homebrew, VS Code, OMP including MCP-NixOS, and Claude Code) at 06:17 and 18:17. Actual starts may be delayed. The first successful apps publication or current no-op also resolves outstanding issues from the retired Brew, OMP and Claude groups; a failed apps run leaves those issues open and uses its own canonical report. A successful `all` run can still resolve all groups and ungrouped legacy failures. Unchanged groups skip the native build matrix. A changed lockfile is published only after all three native builds validate the exact candidate. If validation fails, the last published lockfile stays in place. A lightweight hourly workflow retries a failed group from current `main` between one and 24 hours after failure, only when GitHub explicitly reports that its macOS hosted runner was never acquired, both Linux builds attested the exact tree, and the publisher was skipped or stopped at the exact missing-Mac check before committing or pushing. A mismatched attestation, stale main SHA, build error, manual cancellation or ambiguous failure is not retried automatically. The automatic retry workflow defers if it sees three or more fresh dispatches for the group in the preceding 24 hours, counting both manual and automatic starts. This does not restrict manual dispatches or guarantee a hard cap if a new run starts concurrently. Manual reruns of a previous attempt are not eligible for automatic dispatch. The retry workflow's manual dispatch is read-only. Dependabot updates Go modules and GitHub Actions. A trusted default-branch workflow prepares and validates the matching Nix vendor hash for eligible Go dependency PRs, then updates only that hash on the still-current PR head. Review the [Go dependency update procedure](go-dependency-updates.md); GitHub may require approval for native CI after an automation-generated commit.

To update locally, run `just update`, review the lockfile and preview before activation. Do not commit unrelated local updates by accident.

The repository-local OMP MCP configuration launches `mcp-nixos` directly from the Home Manager package, without `uvx` downloading a server at startup. MCP-NixOS follows the shared nixpkgs and is pinned to a stable upstream release tag. For a newer release, review the upstream release notes, update its tag in `flake.nix`, run `nix flake update mcp-nixos`, and validate the native stdio smoke on the candidate before merging. Scheduled lock updates never follow an upstream development branch for this server.

## Rollback

Rollback on macOS: `sudo darwin-rebuild --rollback`. On Linux, use `home-manager generations` and the selected generation's `activate` script. NixOS uses its own host rollback. Mutable apps and data (including previously uninstalled apps) are not restored by a Nix generation rollback.

## Repository layout

- [`flake.nix`](../flake.nix), `flake.lock` and [`flake/`](../flake/): pinned inputs, platforms and flake-parts outputs.
- [`hosts/`](../hosts/): per-machine macOS system configuration.
- [`home/modules/`](../home/modules/): shared user configuration.
- [`modules/`](../modules/): reusable NixOS and macOS system modules; [`modules/darwin/`](../modules/darwin/) manages Homebrew and Setapp.
- [`nix/`](../nix/): packaged manager and shared Nix checks. [`nix/activation/`](../nix/activation/) contains independent Homebrew and Firefox activation guards.
- [`tui/`](../tui/): the shared Go CLI, TUI and tested internal management packages.
- [`scripts/`](../scripts/): two independent bootstrap helpers (doctor and personal source materialization). [`justfile`](../justfile): familiar commands.
- [`tests/`](../tests/): isolated regression fixtures and native smoke tests.
