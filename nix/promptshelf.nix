{
  callPackage,
  fetchurl,
  lib,
  stdenvNoCC,
}:

let
  version = "0.6.0";
in
if stdenvNoCC.hostPlatform.isLinux then
  callPackage ./promptshelf-linux.nix { inherit version; }
else
  stdenvNoCC.mkDerivation {
    pname = "promptshelf";
    inherit version;

    src = fetchurl {
      url = "https://github.com/ETSoftwareStudio/promptshelf/releases/download/v${version}/PromptShelf-v${version}-macos-universal.app.tar.gz";
      hash = "sha256-pfDYaLHE9lMu9DhmvfZvy3NplUwwO2Vz9gCw8O+x7LI=";
    };

    # The upstream app is signed and notarized. Preserve the bundle unchanged.
    dontUnpack = true;
    dontFixup = true;

    installPhase = ''
      runHook preInstall
      mkdir -p "$out/Applications" "$out/bin"
      tar -xzf "$src" -C "$out/Applications"
      # The signed executable selects its CLI when invoked with this basename.
      ln -s "$out/Applications/PromptShelf.app/Contents/MacOS/promptshelf-desktop" "$out/bin/shelf"
      runHook postInstall
    '';

    meta = {
      description = "Local-first Markdown prompt library with Git and MCP support";
      homepage = "https://github.com/ETSoftwareStudio/promptshelf";
      license = lib.licenses.mit;
      platforms = lib.platforms.darwin;
      mainProgram = "shelf";
    };
  }
