{
  inputs,
  config,
  lib,
  ...
}:
let
  inherit (inputs)
    self
    nixpkgs
    home-manager
    nix-darwin
    nix-homebrew
    brew-tap-core
    brew-tap-cask
    brew-tap-pvetui
    brew-tap-snip
    brew-tap-fuse-t
    brew-tap-rar
    brew-tap-flux-markdown
    brew-tap-setapp
    omp-nix
    mcp-nixos
    nixvim
    nix4vscode
    firefox-darwin
    betterfox
    claude-code-nix
    ;
  checkSchemaVersion =
    personal:
    let
      schemaVersion = personal.schemaVersion or 1;
    in
    if builtins.isInt schemaVersion && schemaVersion == 1 then
      personal
    else
      throw "Unsupported personal configuration schemaVersion (expected integer 1)";
  identity = checkSchemaVersion (builtins.fromJSON (builtins.readFile ../identity.json));
  inherit (identity) username hostname;

  linuxSystems = builtins.filter (lib.hasSuffix "-linux") config.systems;

  # Standalone Home Manager, for Linux hosts that are not managed by this
  # flake as NixOS (or that are not NixOS at all).
  mkLinuxHome =
    system:
    home-manager.lib.homeManagerConfiguration {
      pkgs = nixpkgs.legacyPackages.${system};
      extraSpecialArgs = { inherit username identity; };
      modules = [
        self.homeModules.default
        ../home/standalone.nix
      ];
    };
in
{
  flake = {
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
        ../hosts/darwin.nix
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
            extraSpecialArgs = { inherit username identity; };
            users.${username}.imports = [
              self.homeModules.default
              (import ../home/modules/vscode.nix { inherit nix4vscode brew-tap-cask; })
              (import ../home/modules/firefox.nix { inherit firefox-darwin betterfox; })
              ../home/modules/firefox-extension-settings.nix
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
    # Import the upstream OMP module statically: _module.args are only available
    # after imports have been resolved. Consumers only need to supply username.
    homeModules.default = {
      imports = [
        ../home/default.nix
        omp-nix.homeManagerModules.default
      ];
      _module.args = {
        inherit
          identity
          mcp-nixos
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
      import ../modules/nixos.nix {
        inherit
          self
          home-manager
          ;
        inherit (checked) username;
        identity = checked;
      };
  };
}
