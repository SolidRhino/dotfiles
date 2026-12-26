# Setapp is not a native Brewfile type. Share the declared Nix option with
# Home Manager and the exact-source preview/reconciliation in just switch.
{
  config,
  lib,
  username,
  ...
}:

{
  options.homebrew.setappApps = lib.mkOption {
    type = lib.types.listOf lib.types.str;
    description = "Setapp apps to reconcile through setapp-cli on just switch.";
  };

  config.home-manager.users.${username}.home.file.".setapp/bundle".text = lib.concatMapStrings (
    name: name + "\n"
  ) config.homebrew.setappApps;
}
