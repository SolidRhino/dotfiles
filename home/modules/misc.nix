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
    # mackup reads both files and runs only on macOS.
    ".mackup.cfg".text = ''
      [storage]
      engine = icloud

      [mackup]
      mode = copy

      [applications_to_ignore]
      fish
      git
      lazygit
      mackup
      mise
      neovim
      ssh
      starship
      wget
    '';

    ".mackup/intellijidea-modern.cfg".text = ''
      [application]
      name = IntelliJ IDEA (modern)

      [configuration_files]
      Library/Application Support/JetBrains/IntelliJIdea2025.3
      Library/Application Support/JetBrains/IntelliJIdea2026.2
    '';
  };

  # 1Password shell plugins, written by `op plugin init`. Sourcing is guarded
  # inside the file, so a host without plugins is unaffected.
  xdg.configFile."fish/conf.d/op-plugins.fish".text = ''
    if test -f ~/.config/op/plugins.sh
      source ~/.config/op/plugins.sh
    end
  '';
}
