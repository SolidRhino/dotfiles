{ inputs, ... }:
{
  perSystem =
    {
      inputs',
      config,
      lib,
      pkgs,
      system,
      ...
    }:
    {
      # Keep exactly the package set used by the standalone configurations.
      _module.args.pkgs = inputs.nixpkgs.legacyPackages.${system};

      # Build and smoke-test the exact editor input separately before the
      # full native generation, so editor regressions fail early.
      checks = {
        nixvim = inputs'.nixvim.packages.default;
      }
      // import ../nix/offline-checks.nix {
        inherit pkgs;
        manager = config.packages.dotfiles;
      };

      # A packaged CLI/TUI entry point shared by all supported platforms.
      packages.dotfiles = import ../nix/dotfiles-manager.nix { inherit pkgs; };
      apps.dotfiles.program = lib.getExe config.packages.dotfiles;

      # nixfmt-tree rather than plain nixfmt: `nix fmt` with no arguments then
      # formats the whole repo (treefmt), and `nix fmt -- --ci` checks it.
      formatter = pkgs.nixfmt-tree;

      # Tools exposed through `nix develop` and used by the justfile.
      devShells.default = pkgs.mkShell {
        packages = import ../nix/dev-tools.nix {
          inherit pkgs;
          includeNom = true;
        };
      };
    };
}
