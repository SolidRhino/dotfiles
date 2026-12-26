# Standalone Home Manager entrypoint, for Linux hosts that are not NixOS.
# NixOS and nix-darwin get the home directory from `users.users`, so only
# this mode has to state it, and only this mode needs the genericLinux glue
# that registers the user profile outside of /etc/profiles.
{ username, ... }:

{
  home.homeDirectory = "/home/${username}";

  targets.genericLinux.enable = true;

  imports = [ ./default.nix ];
}
