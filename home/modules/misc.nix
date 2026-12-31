# Small files and app-owned backup configuration. The macOS-only pieces are guarded
# because Mackup does not exist for the Linux configurations.
{ pkgs, lib, ... }:

let
  inherit (pkgs.stdenv.hostPlatform) isDarwin;
in
{
  home.file = {
    # Suppresses the "last login" banner.
    ".hushlogin".text = "";
  }
  // lib.optionalAttrs isDarwin {
    # Use only repository-owned application definitions with audited individual
    # preference files. Mackup otherwise treats an empty allowlist as all apps.
    ".mackup.cfg".text = builtins.readFile ../mackup/mackup.cfg;
    ".mackup/dotfiles-keyboard-preferences.cfg".text =
      builtins.readFile ../mackup/apps/dotfiles-keyboard-preferences.cfg;
    ".mackup/dotfiles-rectangle-preferences.cfg".text =
      builtins.readFile ../mackup/apps/dotfiles-rectangle-preferences.cfg;
    ".mackup/dotfiles-intellij-preferences.cfg".text =
      builtins.readFile ../mackup/apps/dotfiles-intellij-preferences.cfg;
  };

  # 1Password shell plugins, written by `op plugin init`. Sourcing is guarded
  # inside the file, so a host without plugins is unaffected.
  xdg.configFile."fish/conf.d/op-plugins.fish".text = ''
    if test -f ~/.config/op/plugins.sh
      source ~/.config/op/plugins.sh
    end
  '';
}
