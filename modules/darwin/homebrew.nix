{
  config,
  lib,
  pkgs,
  username,
  homebrewTaps,
  identity,
  ...
}:

let
  checkPath = lib.makeBinPath [
    pkgs.gitMinimal
    pkgs.coreutils
    pkgs.findutils
    pkgs.gnugrep
  ];
  mkCheckScript =
    name: path:
    pkgs.writeShellScript name ''
      export PATH=${checkPath}:$PATH
      ${builtins.readFile path}
    '';
  checkPrefix = mkCheckScript "check-homebrew-prefix" ../../nix/activation/check-homebrew-prefix.sh;
  prepareTaps = mkCheckScript "prepare-homebrew-taps" ../../nix/activation/prepare-homebrew-taps.sh;
  inherit (config.homebrew) prefix;
  prefixArg = lib.escapeShellArg prefix;
  brewBin = "${prefix}/bin/brew";
in
{
  assertions = [
    {
      assertion =
        !(lib.any (name: builtins.match "(.*\/)?firefox(@.*)?" name != null) identity.homebrew.casks);
      message = "Firefox is managed by Home Manager; remove the Firefox cask from personal configuration before activation (never zap the profile).";
    }
  ];

  nix-homebrew = {
    enable = true;
    user = username;
    # Adopt the official Apple Silicon installation, preserving package state.
    autoMigrate = true;
    enableRosetta = false;
    # Pin every tap through the same flake lock as Homebrew itself.
    taps = homebrewTaps;
    mutableTaps = false;
    # Preserve the shell policy in this repo; fish already runs brew shellenv.
    enableBashIntegration = false;
    enableFishIntegration = false;
    enableZshIntegration = false;
  };

  system = {
    # Fail before any migration if the prefix is incomplete or its existing
    # tracked Homebrew code has been modified locally.
    checks.text = lib.mkBefore ''
      ${checkPrefix} ${prefixArg} >/dev/null
      ${prepareTaps} preview ${prefixArg} >/dev/null
      # Homebrew zap would delete Firefox profile data. Require a deliberate
      # non-zap migration before switching to the Nix-managed app.
      for cask in ${prefixArg}/Caskroom/firefox ${prefixArg}/Caskroom/firefox@*; do
        if [ -d "$cask" ]; then
          echo "Firefox cask found; migrate it without zap before activating Nix Firefox." >&2
          exit 1
        fi
      done
    '';

    activationScripts = {
      # nix-homebrew refuses to replace a real Taps directory. Move it into a
      # retained backup before its setup script creates the immutable store link.
      setup-homebrew.text = lib.mkBefore ''
        ${prepareTaps} migrate ${prefixArg}
      '';

      # Upgrade transitive formulae too, after Bundle has established package-level
      # trust. Activation uses a different trust store from the interactive shell.
      # Keep --no-ask for unattended Brew 7 upgrades; failure is non-fatal.
      postActivation.text = lib.mkAfter ''
        echo >&2 "Homebrew formula upgrade..."
        if [ -x "${brewBin}" ]; then
          # Activation runs as root under `env -i` with a minimal PATH; brew needs
          # its own prefix first or it refuses to run outside a Homebrew shim.
          sudo --preserve-env=PATH --user=${lib.escapeShellArg username} --set-home \
            env PATH="${prefix}/bin:$PATH" \
              HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_AUTOREMOVE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 \
            "${brewBin}" upgrade --formula --no-ask \
            || echo >&2 "warning: brew upgrade --formula failed; some formulae may be outdated"
        fi
      '';
    };
  };

  # Nix supplies CLI tools except for the documented Homebrew fallbacks.
  # Homebrew also installs GUI applications.
  homebrew = {
    enable = true;

    # Home Manager owns Fish's brew shell integration.
    enableFishIntegration = false;

    # Taps and Brew's own implementation follow flake.lock, not brew update.
    global.autoUpdate = false;

    onActivation = {
      # Upgrade against locked taps, never advance them at activation.
      autoUpdate = false;
      upgrade = true;

      # Install/upgrade only. The shared manager performs the explicitly
      # confirmed zap after rechecking the removal plan against this installation.
      cleanup = "none";
      extraEnv = {
        HOMEBREW_NO_AUTOREMOVE = "1";
        HOMEBREW_NO_INSTALL_CLEANUP = "1";
        HOMEBREW_BUNDLE_INSTALL_CLEANUP = "";
        HOMEBREW_BUNDLE_FORCE_INSTALL_CLEANUP = "";
      };
    };

    # Derive short Brewfile names from the immutable tap map; trust packages,
    # never entire third-party taps.
    taps = map (name: builtins.replaceStrings [ "/homebrew-" ] [ "/" ] name) (
      builtins.attrNames config.nix-homebrew.taps
    );

    # Keep Brew CLI exceptions: emergency Fish, Darwin-broken gnuplot/grip,
    # newer tree-sitter-cli and the unofficial Setapp CLI. Neovide's Neovim
    # dependency is retained by Bundle; the active nvim comes from Nix.
    brews = [
      "fish"
      "gnuplot"
      "grip"
      "tree-sitter-cli"
      "maximlevey/tap/setapp-cli"
      # Native macOS build frontends expect these tools in the Brew prefix.
      "uv"
      "xcodegen"
      "zstd"
      "glslang"
    ];

    # Include auto-updating casks when resolving newer pinned versions.
    greedyCasks = true;

    # Fully qualified names emit package-level trust for third-party casks.
    casks = identity.homebrew.casks;

    # Managed through setapp-cli by just switch, not Homebrew's native Bundle.
    setappApps = identity.homebrew.setappApps;

    masApps = identity.homebrew.masApps;
  };
}
