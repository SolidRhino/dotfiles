{ firefox-darwin, betterfox }:
{
  pkgs,
  lib,
  config,
  ...
}:
let
  # Select just the official ESR binary; do not override the rest of nixpkgs.
  firefox = (firefox-darwin.overlay pkgs pkgs).firefox-esr-bin;
  userJs = builtins.readFile "${betterfox}/user.js";
  firefoxVersion = builtins.match ''([0-9]+)\.[0-9]+\.[0-9]+esr'' firefox.version;
  betterfoxVersions = lib.filter (match: match != null) (
    map (builtins.match ''[[:space:]]*\*[[:space:]]*version: ([0-9]+)(\.[0-9]+)? ESR[[:space:]]*\*'') (
      lib.splitString "\n" (builtins.replaceStrings [ "\r" ] [ "" ] userJs)
    )
  );
  esrMajor = if firefoxVersion != null then builtins.head firefoxVersion else null;
  betterfoxMajor =
    if builtins.length betterfoxVersions == 1 then
      builtins.head (builtins.head betterfoxVersions)
    else
      null;
  compatible = esrMajor != null && esrMajor == betterfoxMajor;
in
{
  assertions = [
    {
      assertion = compatible;
      message = "Firefox ESR ${firefox.version} and Betterfox must target the same ESR major; update the Betterfox ESR input before publishing.";
    }
  ];

  programs.firefox = {
    enable = true;
    package = firefox;
    # The unmodified Mozilla-signed app uses the normal Firefox data directory.
    configPath = "Library/Application Support/Firefox";
    policies = {
      DisableAppUpdate = true; # Nix owns browser updates.
      # Declare the extension IDs but let Firefox select signed compatible
      # versions and apply extension security updates independently.
      ExtensionSettings = {
        "uBlock0@raymondhill.net" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/ublock-origin/latest.xpi";
        };
        "{d634138d-c276-4fc8-924b-40a0ea21d284}" = {
          installation_mode = "normal_installed";
          install_url = "https://addons.mozilla.org/firefox/downloads/latest/1password-x-password-manager/latest.xpi";
        };
      };
    };
    profiles.default = {
      id = 0;
      isDefault = true;
      extraConfig = userJs;
    };
  };

  # An existing unmanaged profile registry must be migrated intentionally,
  # not silently moved aside by Home Manager's automatic backup extension.
  home.activation.checkFirefoxProfile = lib.hm.dag.entryBefore [ "checkLinkTargets" ] ''
    firefoxDir=${lib.escapeShellArg "${config.home.homeDirectory}/Library/Application Support/Firefox"}
    if [ -e "$firefoxDir/profiles.ini" ] && [ ! -e ${lib.escapeShellArg "${config.home.homeDirectory}/.config/dotfiles/firefox.json"} ]; then
      echo "An unmanaged Firefox profile exists; back it up and migrate it before activation." >&2
      exit 1
    fi
  '';

  # Read-only diagnostics use this generated manifest rather than guessing the
  # installed version from Homebrew or launching a browser session.
  home.file.".config/dotfiles/firefox.json".text = builtins.toJSON {
    inherit (firefox) version;
    inherit esrMajor betterfoxMajor;
  };
}
