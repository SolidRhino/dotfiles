# System + user configuration for a NixOS host (server or Linux desktop).
#
# The flake binds the first set of arguments, so an importing host only needs:
#
#   modules = [ inputs.dotfiles.nixosModules.default ];
#
# This module wires Home Manager and the user account; it deliberately leaves
# the boot loader, file systems, hostname and login shell to the host, because
# those describe the machine rather than the dotfiles. Overridable values use
# `mkDefault` / `mkAfter` so a host can still disagree.
{
  self,
  home-manager,
  username,
  identity,
  omp-nix,
  mcp-nixos,
  nixvim,
  claude-code-nix,
}:
{
  lib,
  ...
}:

{
  imports = [ home-manager.nixosModules.home-manager ];

  users.users.${username} = {
    isNormalUser = lib.mkDefault true;

    # Appended rather than assigned, so a host can add groups of its own.
    extraGroups = lib.mkAfter [ "wheel" ];
  };

  home-manager = {
    useGlobalPkgs = true;

    # NixOS puts /etc/profiles/per-user/<user> on PATH, so packages go there
    # instead of into the user's own Nix profile.
    useUserPackages = true;

    backupFileExtension = "hm-backup";
    extraSpecialArgs = {
      inherit
        username
        identity
        omp-nix
        mcp-nixos
        nixvim
        claude-code-nix
        ;
    };
    users.${username}.imports = [ self.homeModules.default ];
  };

  programs.fish.enable = lib.mkDefault true;

  nix.settings.experimental-features = [
    "nix-command"
    "flakes"
  ];
}
