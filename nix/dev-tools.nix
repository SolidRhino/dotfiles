# Shared dev tools; shell includes the build monitor on all platforms.
{
  pkgs,
  includeNom ? pkgs.stdenv.hostPlatform.isLinux,
}:
with pkgs;
[
  deadnix
  jq
  just
  nixd
  nixfmt
  nixfmt-tree
  nh
  statix
]
++ lib.optionals includeNom [ nix-output-monitor ]
