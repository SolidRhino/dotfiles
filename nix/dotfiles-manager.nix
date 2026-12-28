{ pkgs }:
pkgs.buildGoModule {
  pname = "dotfiles";
  version = "0.1.0";
  # Exclude identity.json: a materialized host flake may contain private identity.
  src = pkgs.lib.fileset.toSource {
    root = ../.;
    fileset = pkgs.lib.fileset.unions [
      ../tui
      ../scripts/validate-personal.py
    ];
  };
  modRoot = "tui";
  # Go validation tests expect identity.json one directory above modRoot.
  # Generate an inert fixture rather than including a user's real inventory.
  postPatch = ''
    cat > identity.json <<'JSON'
    ${builtins.toJSON {
      schemaVersion = 1;
      profile = "example";
      username = "dotfiles-ci";
      hostname = "dotfiles-ci";
      git = {
        name = "Dotfiles CI";
        email = "ci@example.invalid";
        publicSigningKey = "";
      };
      sshHosts = {
        example = "example";
      };
      firefox.skipTermsOfUse = false;
      homebrew = {
        casks = [
          "setapp"
          "visual-studio-code"
        ];
        setappApps = [ "Example app" ];
        masApps = { };
      };
    }}
    JSON
  '';

  vendorHash = "sha256-iptclieSWwndsaV97S1RW6cqGc5DJdMQcoaMBG/hy0M=";

  nativeBuildInputs = [ pkgs.makeWrapper ];
  nativeCheckInputs =
    with pkgs;
    [
      age
      sops
      python3
      git
      jq
      just
      bash
    ]
    ++ lib.optionals stdenv.hostPlatform.isDarwin [
      # The sandbox cannot query the host's SystemConfiguration daemon.
      # This fixture is used only by the Go checks, never by the installed app.
      (writeShellScriptBin "scutil" ''
        test "$*" = "--get LocalHostName"
        echo dotfiles-test-host
      '')
    ];

  postInstall = ''
    mv "$out/bin/tui" "$out/bin/dotfiles"
    wrapProgram "$out/bin/dotfiles" \
      --suffix PATH : "${
        pkgs.lib.makeBinPath (
          with pkgs;
          [
            age
            sops
            python3
            git
            jq
            just
            bash
          ]
        )
      }"
  '';

  meta.mainProgram = "dotfiles";
}
