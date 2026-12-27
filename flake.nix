{
  description = "Declarative dotfiles: nix-darwin, home-manager, NixOS";

  inputs = {
    # One nixpkgs for every platform: nixos-unstable carries the aarch64-darwin
    # package set too, so the Mac, Linux desktops and the NixOS server share a
    # single pin and one flake.lock.
    #
    # Unstable means nix-darwin and home-manager must track their `master`
    # branches; nix-darwin asserts that its release matches nixpkgs' release,
    # and master is the only branch that follows unstable (currently 27.05).
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

    # Install and pin the Homebrew implementation; nix-darwin owns packages.
    nix-homebrew.url = "github:zhaofengli/nix-homebrew";

    # All Homebrew taps are source inputs, not executable flakes.
    brew-tap-core = {
      url = "github:Homebrew/homebrew-core";
      flake = false;
    };
    brew-tap-cask = {
      url = "github:Homebrew/homebrew-cask";
      flake = false;
    };
    brew-tap-pvetui = {
      url = "github:devnullvoid/homebrew-pvetui";
      flake = false;
    };
    brew-tap-snip = {
      url = "github:edouard-claude/homebrew-tap";
      flake = false;
    };
    brew-tap-fuse-t = {
      url = "github:macos-fuse-t/homebrew-cask";
      flake = false;
    };
    brew-tap-rar = {
      url = "github:ustinka/homebrew-rar";
      flake = false;
    };
    brew-tap-setapp = {
      url = "github:maximlevey/homebrew-tap";
      flake = false;
    };
    brew-tap-flux-markdown = {
      url = "github:xykong/homebrew-tap";
      flake = false;
    };

    home-manager = {
      url = "github:nix-community/home-manager/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    nix-darwin = {
      url = "github:nix-darwin/nix-darwin/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # omp as a prebuilt release binary, refreshed every two hours by that flake's
    # own CI. nixpkgs builds omp from Rust source and lags stable, and the
    # upstream flake refuses to publish a binary cache, so both are worse here.
    # `follows` keeps this repo on one nixpkgs pin.
    omp-nix = {
      url = "github:SolidRhino/omp-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Use the maintained editor configuration rather than a second plain Neovim.
    # Its optional Refine integration only activates on Macs with Refine installed.
    nixvim = {
      url = "github:SolidRhino/nixvim";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Resolve stable Marketplace extensions against the pinned VS Code cask.
    nix4vscode = {
      url = "github:nix-community/nix4vscode";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Mozilla's signed macOS binary, with the matching ESR user.js pinned separately.
    firefox-darwin = {
      url = "github:bandithedoge/nixpkgs-firefox-darwin";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    betterfox = {
      url = "github:yokoffing/Betterfox/esr153";
      flake = false;
    };

    # Claude Code as Anthropic's prebuilt native binary (Bun single-file
    # executable), refreshed hourly by that flake's own CI. nixpkgs ships
    # claude-code too, but its updates trail Anthropic's release channel by
    # weeks. Its own `packages` import nixpkgs with `allowUnfree = true`, so
    # using them needs no unfree setting here; `follows` shares our pin.
    claude-code-nix = {
      url = "github:sadjow/claude-code-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      home-manager,
      nix-darwin,
      nix-homebrew,
      brew-tap-core,
      brew-tap-cask,
      brew-tap-pvetui,
      brew-tap-snip,
      brew-tap-fuse-t,
      brew-tap-rar,
      brew-tap-flux-markdown,
      brew-tap-setapp,
      omp-nix,
      nixvim,
      nix4vscode,
      firefox-darwin,
      betterfox,
      claude-code-nix,
      ...
    }:
    let
      checkSchemaVersion =
        personal:
        let
          schemaVersion = personal.schemaVersion or 1;
        in
        if builtins.isInt schemaVersion && schemaVersion == 1 then
          personal
        else
          throw "Unsupported personal configuration schemaVersion (expected integer 1)";
      identity = checkSchemaVersion (builtins.fromJSON (builtins.readFile ./identity.json));
      inherit (identity) username hostname;

      darwinSystems = [ "aarch64-darwin" ];
      linuxSystems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      allSystems = darwinSystems ++ linuxSystems;

      forAllSystems = nixpkgs.lib.genAttrs allSystems;

      # Standalone Home Manager, for Linux hosts that are not managed by this
      # flake as NixOS (or that are not NixOS at all).
      mkLinuxHome =
        system:
        home-manager.lib.homeManagerConfiguration {
          pkgs = nixpkgs.legacyPackages.${system};
          extraSpecialArgs = {
            inherit
              username
              identity
              omp-nix
              nixvim
              claude-code-nix
              ;
          };
          modules = [ ./home/standalone.nix ];
        };

      # Tools this repo is developed with, exposed through `nix develop` and
      # used by the justfile.
      devTools =
        pkgs:
        import ./nix/dev-tools.nix {
          inherit pkgs;
          includeNom = true;
        };
    in
    {
      # macOS: nix-darwin wraps Home Manager, so one rebuild covers the system
      # and the user. The attribute name must match `scutil --get
      # LocalHostName`, which is what `darwin-rebuild` picks when it is called
      # without `--flake .#name`.
      darwinConfigurations.${hostname} = nix-darwin.lib.darwinSystem {
        specialArgs = {
          inherit username identity;
          homebrewTaps = {
            "homebrew/homebrew-core" = brew-tap-core;
            "homebrew/homebrew-cask" = brew-tap-cask;
            "devnullvoid/homebrew-pvetui" = brew-tap-pvetui;
            "edouard-claude/homebrew-tap" = brew-tap-snip;
            "macos-fuse-t/homebrew-cask" = brew-tap-fuse-t;
            "ustinka/homebrew-rar" = brew-tap-rar;
            "xykong/homebrew-tap" = brew-tap-flux-markdown;
            "maximlevey/homebrew-tap" = brew-tap-setapp;
          };
        };
        modules = [
          ./hosts/darwin.nix
          nix-homebrew.darwinModules.nix-homebrew
          home-manager.darwinModules.home-manager
          {
            home-manager = {
              useGlobalPkgs = true;

              # Install user packages into ~/.nix-profile rather than
              # /etc/profiles/per-user/<user>. The login shell is Nix's
              # fish, which reads its own store's etc/fish rather than
              # nix-darwin's /etc/fish; ~/.nix-profile/bin is already
              # on its PATH through the Home Manager fish configuration.
              useUserPackages = false;

              backupFileExtension = "hm-backup";
              extraSpecialArgs = {
                inherit
                  username
                  identity
                  omp-nix
                  nixvim
                  claude-code-nix
                  ;
              };
              users.${username}.imports = [
                ./home/default.nix
                (import ./home/modules/vscode.nix { inherit nix4vscode brew-tap-cask; })
                (import ./home/modules/firefox.nix { inherit firefox-darwin betterfox; })
              ];
            };
          }
        ];
      };

      # Linux (any distro): `home-manager switch --flake .#dotfiles-ci@x86_64-linux`
      homeConfigurations = builtins.listToAttrs (
        map (system: {
          name = "${username}@${system}";
          value = mkLinuxHome system;
        }) linuxSystems
      );

      # The shared user configuration, for flakes that already provide `pkgs`.
      # Bind package inputs here; importing hosts only need to supply username.
      homeModules.default = {
        imports = [ ./home/default.nix ];
        _module.args = {
          inherit
            identity
            omp-nix
            nixvim
            claude-code-nix
            ;
        };
      };

      # System + user configuration for a NixOS host. The extra arguments are
      # bound here so an importing host only writes
      # `modules = [ inputs.dotfiles.nixosModules.default ];`.
      nixosModules.default = self.lib.mkNixosModule identity;

      # Hosts supply their own non-secret identity rather than using the CI fixture.
      lib.mkNixosModule =
        personal:
        let
          checked = checkSchemaVersion personal;
        in
        import ./modules/nixos.nix {
          inherit
            self
            home-manager
            omp-nix
            nixvim
            claude-code-nix
            ;
          inherit (checked) username;
          identity = checked;
        };

      # Build and smoke-test the exact editor input separately before the
      # full native generation, so editor regressions fail early.
      checks = forAllSystems (system: {
        nixvim = nixvim.packages.${system}.default;
      });

      # nixfmt-tree rather than plain nixfmt: `nix fmt` with no arguments then
      # formats the whole repo (treefmt), and `nix fmt -- --ci` checks it.
      formatter = forAllSystems (system: nixpkgs.legacyPackages.${system}.nixfmt-tree);

      devShells = forAllSystems (system: {
        default = nixpkgs.legacyPackages.${system}.mkShell {
          packages = devTools nixpkgs.legacyPackages.${system};
        };
      });
    };
}
