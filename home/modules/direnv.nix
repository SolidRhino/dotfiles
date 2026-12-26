# Directory-scoped environments. direnv's fish hook runs after mise's activation
# because Home Manager appends it with `mkAfter`; mise handles global runtimes and
# direnv only supplies what a single project asks for.
_:

{
  programs.direnv = {
    enable = true;
    enableFishIntegration = true;

    # Left false: this option owns the whole ~/.config/git/ignore file, and
    # modules/git.nix already declares that list (including `.direnv/`). Enabling
    # both would race for the same path.
    enableGitIntegration = false;

    # Default on, declared here so the flake's `use flake` path is explicit:
    # it caches the dev-shell derivation instead of re-evaluating on each cd.
    nix-direnv.enable = true;
  };
}
