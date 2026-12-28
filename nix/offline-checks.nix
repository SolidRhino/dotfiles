# Pure regression checks. Never access the real home, browser, or Nix daemon.
{ pkgs }:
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
        ../scripts/firefox-doctor.py
        ../scripts/smoke-firefox-runtime.py
        ../scripts/test-firefox-addons.py
        ../scripts/test-firefox-doctor.py
        ../scripts/test-firefox-runtime.py
      ]
      [
        "scripts/test-firefox-addons.py"
        "scripts/test-firefox-doctor.py"
        "scripts/test-firefox-runtime.py"
      ];

  lockGroups =
    mkCheck "lock-groups"
      [
        ../flake.lock
        ../scripts/update-flake-group.py
        ../scripts/test-update-flake-group.py
      ]
      [ "scripts/test-update-flake-group.py" ];

  appSync =
    mkCheck "app-sync"
      [
        ../scripts/setapp-sync.py
        ../scripts/vscode-sync.py
        ../scripts/test-setapp.py
        ../scripts/test-vscode.py
      ]
      [
        "scripts/test-setapp.py"
        "scripts/test-vscode.py"
      ];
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
