# Declarative Firefox add-on settings

[Back to the README](../README.md) · [Firefox configuration](firefox.md)

Home Manager declares public, portable [settings presets](../home/firefox/extension-settings.json) for five signed add-ons. Unlike enterprise policies, these extensions do not expose a general administrator settings API. Their local `storage.sync` areas still work with Mozilla account sync disabled. See [Mozilla's storage API](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/storage/sync).

The presets contain only selected non-secret preferences:

| Add-on | Preset |
| --- | --- |
| SponsorBlock | Skipped-time display, muting, audio notice, notice duration |
| DeArrow | Crowdsourced titles, title and thumbnail replacement, emoji cleanup |
| Adaptive Tab Bar Colour | Dynamic colours and default contrast thresholds |
| Consent-O-Matic | Default refusal of optional consent categories |
| Copy as Markdown | ATX headings and fenced code blocks |

The first four match the verified add-on defaults; Copy as Markdown uses the conventional Markdown style for GitHub and code. These are deliberately **optional one-time restore presets**, not automatically enforced browser preferences. They do not replace existing extension exports or assume that the current settings are identical. User IDs, contribution statistics, site exceptions, license keys, tokens and similar data stay outside the Nix store. Keep private settings in the [encrypted recovery workflow](firefox.md#extension-settings-backup). Refined GitHub uses its own native export/import because it stores compressed options that may include tokens. Refine Grammar Checker, Free Game Claimer and 1Password use local or app-specific storage; do not treat these presets as full backups.

## Preview and apply

After activating the Nix configuration and allowing Firefox to install the extensions, the files are available under `~/.config/dotfiles/firefox-extension-settings/`. Each extension has a `.preview.js` and `.apply.js` snippet. Read the snippet and review the public values first.

1. Open Firefox's `about:debugging#/runtime/this-firefox` (This Firefox). Select **Inspect** for the intended extension, then the **Console** of that extension's toolbox. Never use a website console or the general browser console.
2. Evaluate the matching `.preview.js` in the extension's console. It reports the proposed public settings and only the names of changed keys, not previous values. This does not write anything.
3. If the preview matches your intended choices, evaluate the matching `.apply.js`. Read the result and open the add-on's own settings to confirm. Restart Firefox if the extension needs to reload settings.
4. Close the toolbox. No remote debugging flag, new extension, signature setting, profile database manipulation or persistent debugger is required.

For example, to view the generated SponsorBlock commands:

```sh
cat ~/.config/dotfiles/firefox-extension-settings/sponsorblock.preview.js
cat ~/.config/dotfiles/firefox-extension-settings/sponsorblock.apply.js
```

The scripts verify the add-on ID before reading storage, write only the declared keys through `browser.storage.sync.set`, merge declared nested consent categories without replacing unknown categories, and verify values after changes. They refuse unexpected consent object formats instead of overwriting them. They never access the extension database directly. If an extension changes its settings schema, stop using its preset and review the upstream release. Do not ignore Firefox's security warnings or paste snippets you have not reviewed.
