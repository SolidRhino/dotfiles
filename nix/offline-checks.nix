# Pure regression checks. Never access the real home, browser, or Nix daemon.
{ pkgs, manager }:
let
  inherit (pkgs) lib;
  mkCheck =
    name: files: tests:
    pkgs.runCommand "dotfiles-${name}-tests"
      {
        src = lib.fileset.toSource {
          root = ../.;
          fileset = lib.fileset.unions files;
        };
        nativeBuildInputs = [ pkgs.python3 ];
      }
      ''
        cd "$src"
        ${lib.concatMapStringsSep "\n" (file: "python3 -B ${lib.escapeShellArg file}") tests}
        touch "$out"
      '';

  firefoxRuntime =
    mkCheck "firefox"
      [
        ../tests/smoke-firefox-runtime.py
        ../tests/test-firefox-runtime.py
      ]
      [
        "tests/test-firefox-runtime.py"
      ];

  firefoxSettings =
    let
      files = (import ../home/modules/firefox-extension-settings.nix { inherit lib; }).home.file;
      snippets = pkgs.linkFarm "firefox-extension-settings-snippets" (
        lib.mapAttrsToList (path: value: {
          name = builtins.baseNameOf path;
          path = pkgs.writeText (builtins.baseNameOf path) value.text;
        }) files
      );
    in
    pkgs.runCommand "dotfiles-firefox-extension-settings-tests"
      {
        src = lib.fileset.toSource {
          root = ../.;
          fileset = lib.fileset.unions [
            ../home/firefox/extension-settings.json
            ../home/firefox/restore-storage-sync.js
            ../tests/test-firefox-settings.mjs
          ];
        };
        nativeBuildInputs = [ pkgs.nodejs ];
        FIREFOX_SETTINGS_SNIPPETS = snippets;
      }
      ''
        cd "$src"
        node --test tests/test-firefox-settings.mjs
        touch "$out"
      '';

  # Group the browser-runtime, declarative settings and Go add-on/doctor
  # fixtures under the existing offline-firefox check.
  firefox = pkgs.linkFarm "dotfiles-firefox-checks" [
    {
      name = "runtime";
      path = firefoxRuntime;
    }
    {
      name = "extension-settings";
      path = firefoxSettings;
    }
    {
      name = "go-addons-and-doctor";
      path = manager;
    }
  ];

  # The package runs the synthetic graph fixtures. This derivation checks
  # exhaustive coverage of the actual public root lock without any fetching.
  lockGroups =
    pkgs.runCommand "dotfiles-lock-groups-tests"
      {
        src = lib.fileset.toSource {
          root = ../.;
          fileset = ../flake.lock;
        };
        nativeBuildInputs = [ manager ];
      }
      ''
        dotfiles _lock-group inputs all "$src/flake.lock" > "$out"
        dotfiles _lock-group verify all "$src/flake.lock" "$src/flake.lock"
      '';

  # The packaged Go executable runs the real helper and rebuild tests in
  # its Nix check phase. Reuse it instead of launching duplicate Python tests.
  appSync = manager;
in
{
  offline-firefox = firefox;
  offline-lock-groups = lockGroups;
  offline-app-sync = appSync;
  offline-tests = pkgs.linkFarm "dotfiles-offline-tests" [
    {
      name = "firefox";
      path = firefox;
    }
    {
      name = "lock-groups";
      path = lockGroups;
    }
    {
      name = "app-sync";
      path = appSync;
    }
  ];
}
