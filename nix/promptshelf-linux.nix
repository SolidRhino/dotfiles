{
  lib,
  version,
  rustPlatform,
  fetchFromGitHub,
  fetchPnpmDeps,
  pnpmConfigHook,
  pnpm_12,
  nodejs_24,
  cargo-tauri,
  pkg-config,
  wrapGAppsHook3,
  glib-networking,
  gtk3,
  libayatana-appindicator,
  librsvg,
  libsoup_3,
  openssl,
  webkitgtk_4_1,
  xdotool,
  git,
}:

rustPlatform.buildRustPackage (finalAttrs: {
  pname = "promptshelf";
  inherit version;

  src = fetchFromGitHub {
    owner = "ETSoftwareStudio";
    repo = "promptshelf";
    tag = "v${version}";
    hash = "sha256-kF65P+USpF0mMFuFB1mM47Qwf/4G+fSH9xZmU3OCuHk=";
  };

  # The upstream desktop crate embeds the CLI and shares its source version.
  cargoRoot = "app/src-tauri";
  buildAndTestSubdir = finalAttrs.cargoRoot;
  cargoHash = "sha256-WqTMdfrhhXtqAy51iZ8kD1G79xA3jpcQj27nzwN473E=";
  cargoBuildFlags = [ "--locked" ];
  pnpmRoot = "app";
  pnpmDeps = fetchPnpmDeps {
    pname = "${finalAttrs.pname}-desktop";
    inherit (finalAttrs) version src;
    sourceRoot = "source/app";
    pnpm = pnpm_12;
    fetcherVersion = 5;
    hash = "sha256-vaZH0/+ErrxewkScEOctgz7nyTVQF3WZ9tLO9cc7l8c=";
  };

  # Use the locked frontend executable rather than the upstream CI's global vp.
  postPatch = ''
    substituteInPlace app/src-tauri/tauri.conf.json \
      --replace-fail '"beforeBuildCommand": "vp build"' '"beforeBuildCommand": "pnpm exec vp build"'
  '';

  nativeBuildInputs = [
    nodejs_24
    pnpm_12
    pnpmConfigHook
    cargo-tauri.hook
    pkg-config
    wrapGAppsHook3
  ];
  buildInputs = [
    glib-networking
    gtk3
    libayatana-appindicator
    librsvg
    libsoup_3
    openssl
    webkitgtk_4_1
    xdotool
  ];

  # Use one wrapper and preserve argv[0]: the upstream executable dispatches
  # to the CLI when called as shelf, before opening any GUI.
  dontWrapGApps = true;
  postFixup = ''
    wrapProgram "$out/bin/promptshelf-desktop" \
      "''${gappsWrapperArgs[@]}" \
      --prefix LD_LIBRARY_PATH : ${lib.makeLibraryPath [ libayatana-appindicator ]} \
      --prefix PATH : ${
        lib.makeBinPath [
          git
          xdotool
        ]
      }
    ln -s promptshelf-desktop "$out/bin/shelf"
  '';

  # Do not open the GUI in a sandbox. The native Home Manager smoke test
  # additionally fills a prompt using an isolated library.
  doCheck = false;
  doInstallCheck = true;
  installCheckPhase = ''
    runHook preInstallCheck
    export HOME=$(mktemp -d) SHELF_NO_UPDATE_CHECK=1
    test "$("$out/bin/shelf" --version)" = "shelf ${version}"
    runHook postInstallCheck
  '';

  meta = {
    description = "Local-first Markdown prompt library with Git and MCP support";
    homepage = "https://github.com/ETSoftwareStudio/promptshelf";
    license = lib.licenses.mit;
    platforms = [
      "x86_64-linux"
      "aarch64-linux"
    ];
    mainProgram = "shelf";
  };
})
