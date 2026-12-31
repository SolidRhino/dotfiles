# Local prompt library

Home Manager installs PromptShelf and the `shelf` CLI on macOS and Linux from the same pinned stable upstream release. macOS retains the official signed and notarized app; x86_64 and aarch64 Linux build the desktop app and its embedded CLI directly from the pinned source with Nix. On Linux, automated paste requires X11; on Wayland, copy to the clipboard instead. The checkout of your prompt library is separate from these public dotfiles. No authentication, personal Git remote, or prompt content belongs in the Nix configuration.

Clone your own private Markdown repository into `~/ai-prompts` using your normal Git authentication. Obsidian, VS Code and Nixvim can also open the same folder without conversion.

On first use, create a writable `~/.config/promptshelf/config.toml` (or use `$XDG_CONFIG_HOME` if set):

```toml
[[library]]
name = "personal"
path = "~/ai-prompts"
personal = true
writes = "commit"
trusted = false

[agents]
allow_writes = false
```

Keep this file writable: the application owns changes to its settings. The untrusted flag prevents automatic execution of shell-based template inputs; agent writes remain restricted to drafts. Do not grant command permissions merely to fill a prompt.

Set `checkUpdates = false` in the same directory's `desktop.toml` so the app does not download installers independently of Nix. The CLI respects `SHELF_NO_UPDATE_CHECK=1`. Keep all credentials and substituted prompt values out of the library. GitHub private repositories are not end-to-end encrypted.

Run `shelf list` to verify the library. To use it in another application, open PromptShelf and copy a selected template. The standard Markdown files remain available if the app is not installed. An MCP integration is optional and should be configured deliberately for each trusted client; it is not enabled automatically.

## Updates

The shared `nix/promptshelf-pins.json` manifest pins the version, macOS archive, Linux source, Cargo vendor and pnpm dependency hashes. The daily `update-promptshelf` workflow checks for a newer published stable release; an unchanged version needs no native builds. It resolves the Linux hashes using the existing package fetchers, builds and tests the same candidate on macOS, Linux x86_64 and Linux aarch64, and verifies the macOS signature and notarization. Only then can it open a pull request changing the pin manifest. The proposing job independently requires a matching exact-tree attestation from each of the three native platforms in the current workflow attempt; an aggregate success with a missing runner or an earlier attempt is insufficient. No automatic merge or system activation is performed.

If a build fails or a runner is unavailable, no candidate is published; the next daily run can try again. The workflow can also be started manually. A release changed in place, an unexpected hash, or an incompatible upstream build requires review. GitHub must allow Actions to open pull requests; a bot-created PR may require approval to run its ordinary checks. Keep that approval separate from merging. Update your local checkout and activate through the normal dotfiles workflow after reviewing the PR.
