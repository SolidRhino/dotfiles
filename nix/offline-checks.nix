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

  firefox =
    mkCheck "firefox"
      [
        ../scripts/check-firefox-addons.py
        ../tests/smoke-firefox-runtime.py
        ../tests/test-firefox-addons.py
        ../tests/test-firefox-runtime.py
      ]
      [
        "tests/test-firefox-addons.py"
        "tests/test-firefox-runtime.py"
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
