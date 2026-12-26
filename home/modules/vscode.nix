{
  nix4vscode,
  brew-tap-cask,
}:
{ pkgs, lib, ... }:
let
  # The cask has a legacy macOS branch and a current branch. Select the
  # highest declared stable version for this modern Apple Silicon host.
  versions = lib.filter (v: v != null) (
    map (builtins.match ''[[:space:]]*version "([0-9]+\.[0-9]+\.[0-9]+)"[[:space:]]*'') (
      lib.splitString "\n" (builtins.readFile "${brew-tap-cask}/Casks/v/visual-studio-code.rb")
    )
  );
  editorVersion = lib.last (lib.sort lib.versionOlder (map builtins.head versions));
  extensions = nix4vscode.lib.${pkgs.stdenv.hostPlatform.system}.forVscodeVersion editorVersion [
    "1password.op-vscode"
    "arrterian.nix-env-selector"
    "biati.ddev-manager"
    "bierner.markdown-mermaid"
    "casualjim.gotemplate"
    "catppuccin.catppuccin-vsc"
    "catppuccin.catppuccin-vsc-icons"
    "catppuccin.catppuccin-vsc-pack"
    "davidanson.vscode-markdownlint"
    "devsense.composer-php-vscode"
    "devsense.intelli-php-vscode"
    "devsense.phptools-vscode"
    "devsense.profiler-php-vscode"
    "docker.docker"
    "donjayamanne.githistory"
    "eamodio.gitlens"
    "editorconfig.editorconfig"
    "fill-labs.dependi"
    "formulahendry.auto-close-tag"
    "formulahendry.auto-rename-tag"
    "github.codespaces"
    "github.vscode-github-actions"
    "github.vscode-pull-request-github"
    "jnoortheen.nix-ide"
    "laravel.vscode-laravel"
    "llvm-vs-code-extensions.lldb-dap"
    "mechatroner.rainbow-csv"
    "mikestead.dotenv"
    "mkhl.direnv"
    "ms-azuretools.vscode-containers"
    "ms-azuretools.vscode-docker"
    "ms-dotnettools.csdevkit"
    "ms-dotnettools.csharp"
    "ms-dotnettools.vscode-dotnet-runtime"
    "ms-vscode-remote.remote-containers"
    "ms-vscode-remote.remote-ssh"
    "ms-vscode-remote.remote-ssh-edit"
    "ms-vscode-remote.remote-wsl"
    "ms-vscode-remote.vscode-remote-extensionpack"
    "ms-vscode.remote-explorer"
    "ms-vscode.remote-server"
    "nefrob.vscode-just-syntax"
    "pinage404.nix-extension-pack"
    "redhat.vscode-yaml"
    "swiftlang.swift-vscode"
    "tailscale.vscode-tailscale"
    "tamasfe.even-better-toml"
  ];
in
{
  programs.vscode = {
    enable = true;
    # Homebrew owns the signed app. The CLI installs pinned VSIX archives
    # into the writable user extension directory (C# Dev Kit needs this).
    package = null;
    mutableExtensionsDir = true;
    profiles.default = {
      mutableUserSettings = true;
      enableUpdateCheck = false;
      enableExtensionUpdateCheck = false;
      userSettings = {
        "extensions.autoUpdate" = false;
        "workbench.colorTheme" = "Catppuccin Mocha";
        "workbench.iconTheme" = "catppuccin-mocha";
        "workbench.startupEditor" = "none";
        "workbench.sideBar.location" = "right";
        "terminal.integrated.defaultProfile.osx" = "fish";
        "telemetry.telemetryLevel" = "off";
        "telemetry.feedback.enabled" = false;
        "docker.lsp.telemetry" = "off";
        "[php]"."editor.defaultFormatter" = "laravel.vscode-laravel";
        "[dockercompose]" = {
          "editor.insertSpaces" = true;
          "editor.tabSize" = 2;
          "editor.autoIndent" = "advanced";
          "editor.quickSuggestions" = {
            other = true;
            comments = false;
            strings = true;
          };
          "editor.defaultFormatter" = "redhat.vscode-yaml";
        };
        "[github-actions-workflow]"."editor.defaultFormatter" = "redhat.vscode-yaml";
        "docker.extension.enableComposeLanguageServer" = true;
        "update.showReleaseNotes" = false;
        "yaml.disableSchemaDetection" = [
          "**/docker-compose.yml"
          "**/docker-compose.yaml"
          "**/docker-compose.*.yml"
          "**/docker-compose.*.yaml"
          "**/compose.yml"
          "**/compose.yaml"
          "**/compose.*.yml"
          "**/compose.*.yaml"
          "**/.github/workflows/*.yml"
          "**/.github/workflows/*.yaml"
          "**/.gitea/workflows/*.yml"
          "**/.gitea/workflows/*.yaml"
          "**/.forgejo/workflows/*.yml"
          "**/.forgejo/workflows/*.yaml"
        ];
        "editor.accessibilitySupport" = "off";
        "nixEnvSelector.useFlakes" = true;
        "direnv.restart.automatic" = true;
      };
      keybindings = [
        {
          key = "cmd+k cmd+e";
          command = "workbench.view.explorer";
        }
        {
          key = "cmd+k cmd+g";
          command = "workbench.view.scm";
        }
        {
          key = "cmd+k cmd+d";
          command = "workbench.view.debug";
        }
        {
          key = "cmd+k cmd+x";
          command = "workbench.extensions.action.showInstalledExtensions";
        }
        {
          key = "cmd+k cmd+b";
          command = "workbench.action.toggleSidebarVisibility";
        }
      ];
    };
  };

  # This is the single desired inventory; store references keep the exact
  # hashed VSIX archives live with the Home Manager generation.
  home.file.".config/vscode/nix4vscode-extensions.json".text = builtins.toJSON {
    inherit editorVersion;
    extensions = map (ext: {
      id = ext.vscodeExtUniqueId;
      inherit (ext) version;
      vsix = toString ext.src;
    }) extensions;
  };
}
