# Evaluate both public NixOS entrypoints as an importing host would.
{
  pkgs,
  self,
  nixpkgs,
  omp-nix,
}:
let
  inherit (pkgs) lib;
  system = pkgs.stdenv.hostPlatform.system;
  fixture = builtins.fromJSON (builtins.readFile ../identity.json);
  customIdentity = fixture // {
    username = "integration-user";
    hostname = "integration-host";
    git = {
      name = "Integration Fixture";
      email = "integration@example.invalid";
      publicSigningKey = "";
    };
  };
  evaluate =
    dotfilesModule:
    (nixpkgs.lib.nixosSystem {
      inherit system;
      modules = [
        dotfilesModule
        {
          nixpkgs.hostPlatform = system;
          system.stateVersion = "27.05";
          networking.hostName = "eval-only";
          boot.loader.grub.enable = false;
          fileSystems."/" = {
            fsType = "ext4";
            device = "/dev/null";
          };
        }
      ];
    }).config;
  default = evaluate self.nixosModules.default;
  custom = evaluate (self.lib.mkNixosModule customIdentity);

  assertConfiguration =
    identity: config:
    let
      inherit (identity) username;
      user = config.users.users.${username};
      home = config.home-manager.users.${username};
    in
    assert user.isNormalUser;
    assert builtins.elem "wheel" user.extraGroups;
    assert config.home-manager.useGlobalPkgs;
    assert config.home-manager.useUserPackages;
    assert home.home.username == username;
    assert home.home.homeDirectory == "/home/${username}";
    assert lib.hasInfix identity.git.email home.xdg.configFile."git/config".text;
    assert home.programs.omp.enable;
    assert home.programs.omp.settings.symbolPreset == "nerd";
    assert home.programs.omp.package.drvPath == omp-nix.packages.${system}.default.drvPath;
    assert lib.hasInfix "$HOME/.omp/agent/config.yml" home.home.activation.ompConfig.data;
    true;
in
assert assertConfiguration fixture default;
assert assertConfiguration customIdentity custom;
assert !(builtins.hasAttr fixture.username custom.home-manager.users);
pkgs.runCommand "public-nixos-module" { } "touch $out"
