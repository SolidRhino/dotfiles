# Local prompt library

On macOS, Home Manager installs the pinned, signed PromptShelf app and the `shelf` CLI from the same upstream release. The checkout of your prompt library is separate from these public dotfiles. No authentication, personal Git remote, or prompt content belongs in the Nix configuration.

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
