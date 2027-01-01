# Evaluate the exported module exactly as a consuming flake would.
{
  pkgs,
  self,
  home-manager,
}:
let
  username = "dotfiles-ci";
  homeDirectory =
    if pkgs.stdenv.hostPlatform.isDarwin then "/Users/${username}" else "/home/${username}";
  evaluate =
    extraSpecialArgs:
    home-manager.lib.homeManagerConfiguration {
      inherit pkgs;
      inherit extraSpecialArgs;
      modules = [
        self.homeModules.default
        { home.homeDirectory = homeDirectory; }
      ];
    };
  home = evaluate { inherit username; };
  customIdentity = (builtins.fromJSON (builtins.readFile ../identity.json)) // {
    git = {
      name = "Integration Fixture";
      email = "integration@example.invalid";
      publicSigningKey = "";
    };
  };
  custom = evaluate {
    inherit username;
    identity = customIdentity;
  };
in
assert home.config.home.username == username;
assert home.config.home.homeDirectory == homeDirectory;
assert home.config.programs.omp.enable;
assert home.config.programs.omp.settings.symbolPreset == "nerd";
assert pkgs.lib.hasInfix "integration@example.invalid"
  custom.config.xdg.configFile."git/config".text;
pkgs.runCommand "public-home-module" { } "touch $out"
