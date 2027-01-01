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
        public-home-module = import ../tests/public-home-module.nix {
          inherit pkgs;
          inherit (inputs) self home-manager;
        };
        ssh-git-portability = import ../tests/ssh-git-portability.nix {
          inherit pkgs;
          inherit (inputs) home-manager;
        };
      }
      // lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux {
        public-nixos-module = import ../tests/public-nixos-module.nix {
          inherit pkgs;
          inherit (inputs) self nixpkgs omp-nix;
        };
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

      # One scanner and one immutable rule set for the hook and CI. The
      # built-in rules do not rely on secret verification by external APIs.
      packages.privacy-scan = pkgs.writeShellApplication {
        name = "privacy-scan";
        runtimeInputs = [
          pkgs.git
          pkgs.gitleaks
        ];
        text = ''
          case "''${1:-}" in
            staged)
              # Check Git's exit status independently of the secret scanner.
              git diff --cached --no-ext-diff --no-textconv >/dev/null
              scan=(--staged)
              ;;
            history)
              git log --format=%H --patch --no-ext-diff --no-textconv HEAD >/dev/null
              scan=(--log-opts="--no-ext-diff --no-textconv HEAD")
              ;;
            *) echo "Usage: privacy-scan {staged|history}" >&2; exit 2 ;;
          esac
          if [[ "$#" != 1 ]]; then
            echo "Usage: privacy-scan {staged|history}" >&2
            exit 2
          fi
          exec gitleaks git --redact=100 --no-banner --verbose \
            --config "${pkgs.writeText "gitleaks-default.toml" ''
              [extend]
              useDefault = true
            ''}" \
            --ignore-gitleaks-allow --gitleaks-ignore-path=/dev/null "''${scan[@]}"
        '';
      };

      # Hooks operate on the real Git index. Run the independent privacy CI
      # against actual commit history rather than a synthetic Nix test repo.
      pre-commit = {
        check.enable = false;
        settings.hooks = {
          gitleaks = {
            enable = true;
            package = config.packages.privacy-scan;
            stages = [ "pre-commit" ];
            always_run = true;
            args = [ "staged" ];
          };
          public-fixture = {
            enable = true;
            name = "Protect public dotfiles";
            package = pkgs.writeShellApplication {
              name = "check-public-fixture";
              runtimeInputs = [
                pkgs.git
                pkgs.jq
              ];
              text = "exec ${lib.getExe pkgs.bash} tests/check-public-fixture.sh --staged";
            };
            entry = lib.getExe config.pre-commit.settings.hooks.public-fixture.package;
            pass_filenames = false;
            always_run = true;
            stages = [ "pre-commit" ];
            formatter = false;
          };
        };
      };

      # Tools exposed through `nix develop` and used by the justfile.
      devShells.default = pkgs.mkShell {
        inputsFrom = [ config.pre-commit.devShell ];
        packages = import ../nix/dev-tools.nix {
          inherit pkgs;
          includeNom = true;
        };
      };
    };
}
