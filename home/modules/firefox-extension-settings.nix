{ lib, ... }:
let
  # Declarative, public presets only. The add-on itself owns its writable
  # storage; never replace storage.js or the underlying browser database.
  presets = builtins.fromJSON (builtins.readFile ../firefox/extension-settings.json);
  helper = builtins.readFile ../firefox/restore-storage-sync.js;
  snippets =
    apply:
    lib.mapAttrs' (
      name: preset:
      lib.nameValuePair
        ".config/dotfiles/firefox-extension-settings/${name}.${if apply then "apply" else "preview"}.js"
        {
          text = ''
            ${helper}(browser, ${builtins.toJSON preset}, ${if apply then "true" else "false"})
          '';
        }
    ) presets;
in
{
  # Materialize reviewable commands, not an activation script. These commands
  # run only when the user explicitly evaluates one in the add-on toolbox.
  home.file = snippets false // snippets true;
}
