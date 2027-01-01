# Standalone Linux additions; flake/configurations.nix imports these alongside
# the shared public Home Manager module.
# NixOS and nix-darwin get the home directory from `users.users`, so only
# this mode has to state it, and only this mode needs the genericLinux glue
# that registers the user profile outside of /etc/profiles.
{ username, ... }:

{
  home.homeDirectory = "/home/${username}";

  targets.genericLinux.enable = true;
}
