# Shared Nix development tools.
{ pkgs, ... }:
{
  home.packages = import ../../nix/dev-tools.nix { inherit pkgs; };
}
