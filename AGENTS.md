# Repository guidelines

This public repository maintains one reproducible dotfiles configuration for Apple Silicon macOS, standalone Home Manager on x86_64/aarch64 Linux and a reusable NixOS module. Use English for code, documentation in the repository, CLI/TUI output and commit messages.

## Working rules

- Inspect the existing configuration and tests first. Preserve behavior; prefer the smallest declarative change rather than another abstraction or duplicate script.
- Keep independent changes in separate pull requests. Verify review-bot findings against the actual code. Do not merge without approval; clean up only confirmed obsolete branches after merging.
- Do not activate systems, remove apps/data, change credentials, rewrite history or garbage-collect generations without explicit approval.
- Test locally with disposable fixtures before relying on native CI. Report what actually passed, what remains untested and whether a failure is code or runner capacity.
- Documentation-only changes must not require the full native build matrix; security checks still apply.

## Architecture

| Path | Responsibility |
| --- | --- |
| `flake.nix`, `flake.lock`, `flake/` | Pinned inputs, flake-parts configuration and development outputs |
| `hosts/darwin.nix` | macOS system, login shell, PAM, Determinate Nix boundary |
| `modules/darwin/` | Homebrew, Mac App Store and Setapp |
| `modules/nixos.nix` | Shared NixOS integration; host owns hardware, boot and network |
| `home/default.nix`, `home/modules/` | Shared user configuration; Firefox and VS Code are macOS-only imports |
| `tui/`, `nix/dotfiles-manager.nix` | Shared Go CLI/TUI, package and isolated tests |
| `nix/activation/`, `scripts/` | Independent activation guards and bootstrap helpers |
| `tests/`, `.github/` | Regression tests, native CI and update automation |

Use the same locked nixpkgs for compatible inputs; keep explicit `follows` relationships. Upstream unstable branches are intentionally pinned where release-compatible inputs require them. Prefer stable released application/extension versions. Do not bump state versions merely to match package releases.

Give every target file one owner. Prefer Home Manager options over raw files or duplicate package declarations. Platform-specific packages and options belong behind `isDarwin`/`isLinux` guards in the appropriate module. Use nixfmt-tree, statix and deadnix; stage new files before Nix evaluates the Git-backed flake. Comments should explain invariants rather than repeat code.

## Privacy and recovery

- `identity.json` must remain fictitious and suitable for public CI.
- Local personal configuration belongs outside the checkout (normally `~/.config/nix-dotfiles/personal.json`). The materialized local Nix source may include **non-secret** identity/app choices; the Nix store is not secret storage.
- Never commit keys, tokens, private IDs, real personal configuration or plaintext extension exports. Do not upload personal builds to public caches. Leave app credentials in the password manager or a runtime secret store.
- Keep whole-file encrypted SOPS/age backups under `personal/` with neutral names. Preserve schema version 1 and legacy unversioned restore compatibility; reject unsupported versions. Never weaken validation, accidentally inspect real private files in CI, or log secret values.
- Keep the existing tracked-fixture and ciphertext checks; Gitleaks pre-commit and the lightweight CI privacy workflow are additional defenses, not replacements. Use the installed `privacy-scan staged` and `privacy-scan history` commands. Initialize the dev shell from a clean checkout before staging changes, and never output secret values.

## Rebuild and application safety

The Go rebuild implementation is shared by CLI/TUI and the `just` wrapper. Build/preview use safe sync; a dirty/divergent/unreachable checkout remains local. Fast-forward must refuse ignored/untracked collisions (`--no-overwrite-ignore`). The immutable personal-source snapshot selected by the preview is the only permitted activation target. A changed source requires a fresh preview; builds/activation must not update the lockfile. Do not duplicate this in the TUI or replace `nh` with unrelated raw activation commands.

- **Darwin:** keep `nix.enable = false`; Determinate owns Nix. Home Manager uses `useUserPackages = false` here and `true` for NixOS. The registered system Fish is `/run/current-system/sw/bin/fish`; preserve both package installation and shell registration. Never enable nix-darwin's Fish config in addition to Home Manager's. Preserve early sourcing of Determinate's Fish hook, Homebrew shellenv and Nix-first PATH; test with an isolated XDG config to exclude universal variables.
- **Homebrew:** immutable taps (`mutableTaps = false`), arm64 prefix only, package-level trust and upgrades against the locked tap map. Adoption must preserve existing tap data and reject nonstandard/dirty prefixes. Native activation is install-only. The manager previews and rechecks the exact Brew removal targets immediately before `zap`, refuses new/unrecognized removals, disables implicit autoremove, and honors removal confirmations. Keep the documented CLI fallbacks, including emergency Fish.
- **Setapp/VS Code:** install/verify before removing undeclared entries; fail safely on inventory drift. Setapp uses the configured user's signed-in catalog and never replaces standalone copies. VS Code is the official editor with stable nix4vscode extensions; its mutable profile remains writable.
- **Firefox:** Home Manager owns the signed ESR app, ESR-matched Betterfox, policy and permitted add-ons. Keep `MOZ_LEGACY_PROFILES=1` for GUI and shell launch. Do not zap a Firefox cask or delete browser profiles. Migration needs a retained backup and explicit approval. Keep encrypted extension exports separate from declarative policies; no raw extension database editing. Never accept Terms of Use on someone's behalf without consent.
- **Git and OMP:** keep public signing key/allowed signers consistent with the Git email; secret keys stay outside the store and are available through the selected SSH agent (1Password on macOS, the regular SSH agent by default on Linux). OMP's module comes from its own flake and copies mutable config rather than symlinking it. Keep ordering where it matters (Fish initialization, Git credential-helper fragments, tmux plugin loading). Use the tool's own parser to test generated settings.

Nix generation rollback cannot restore removed mutable apps or their data. Preserve explicit cleanup confirmations and app-owned data boundaries.

## Testing and updates

```sh
just fmt       # format changed files
just check     # lint and evaluate every supported platform, no activation
just smoke     # native build/smoke tests with public fixture, no activation
just tui-test  # Go and encrypted backup/restore regression tests
```

- Check new Nix files with `just lint`; changes to the NixOS module also require `just eval-nixos`. The user path is the `justfile`/Go manager, not a bespoke test-only script.
- Keep native Linux (x86_64/aarch64) and Apple Silicon macOS validation. Never run real activation or destructive app cleanup in CI. The Firefox runtime smoke only runs on disposable GitHub-hosted macOS runners and must never access a personal browser profile. Local native smokes must isolate app profiles and environment variables; never route VS Code's CLI to an existing editor session.
- Use isolated HOME/XDG directories for shell/editor tests. Do not report a real runtime assertion as checked when only generated files were inspected.
- Commit workflow actions at immutable SHAs with readable release comments. Go dependency updates must agree with the Nix `vendorHash` and pass the pinned package tests. The trusted vendor-hash updater may commit only the validated literal hash to an eligible Dependabot PR head; no PR code in the writer, no auto-merge.
- Scheduled flake updates operate on independent groups. Publication requires all native attestations for the same exact tree and attempt, followed by a fast-forward from the validated base. Never publish stale, unvalidated, partially tested or conflicting candidates. A no-op needs no native build; successful runs close only their own update issue.
- Retry macOS runner shortages only when the workflow confirms positive capacity evidence and cooldown; never auto-retry real build errors, manual cancellations or ambiguous failures. Preserve the trust boundary: read-only validation independent of narrowly scoped writes, no secrets available to untrusted PR code, no automatic merge without authorization.

See [maintenance](docs/maintenance.md), [setup](docs/setup.md), [macOS applications](docs/macos.md) and [Firefox](docs/firefox.md) for operational details.
