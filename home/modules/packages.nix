# Shared user-wide packages. Declared once; macOS and Linux both get them.
#
# Programs with their own Home Manager module (fish, starship, zoxide, atuin,
# mise, direnv, tmux, git, omp) are installed by that module, not
# listed here.
{
  pkgs,
  lib,
  claude-code-nix,
  nixvim,
  ...
}:

{
  # The pinned release is updated by Nix, not by the CLI.
  home.sessionVariables = lib.mkIf pkgs.stdenv.hostPlatform.isDarwin {
    SHELF_NO_UPDATE_CHECK = "1";
  };

  home.packages =
    with pkgs;
    [
      bat
      btop
      cargo
      cargo-binstall
      cargo-update

      # Taken from `claude-code-nix` rather than nixpkgs: same native binary
      # Anthropic publishes, but rebuilt within an hour of a release instead of
      # whenever the nixpkgs pin catches up. That flake instantiates its own
      # pkgs with `allowUnfree = true`, which keeps this repo free of an unfree
      # setting; `nixpkgs.follows` in flake.nix still shares our pin.
      claude-code-nix.packages.${pkgs.stdenv.hostPlatform.system}.default

      clippy
      curl
      difftastic
      eza
      fd
      fzf
      gh
      git-cliff
      lazygit
      # The custom, reproducible Neovim configuration is maintained separately.
      nixvim.packages.${pkgs.stdenv.hostPlatform.system}.default
      opencode
      ripgrep
      rust-analyzer
      rustc
      rustfmt
      shellcheck
      taplo
      tree
      tree-sitter
      unzip
      usage
      wget
      xh
      yamllint
      yq-go
      zellij
    ]
    ++ lib.optionals pkgs.stdenv.hostPlatform.isDarwin [
      # macOS-only tools that Homebrew used to install. They stay in Nix so brew
      # only deals with casks. mas is here as well: nix-darwin puts its own copy on
      # PATH for `brew bundle`, and a manual `mas` still resolves.
      # Global editor/agent commands formerly installed by mise.
      bash-language-server
      fish-lsp
      gopls
      pyright
      typescript-language-server
      vscode-langservers-extracted
      yaml-language-server
      act
      agent-browser
      cmake
      coreutils
      ddev
      dnsmasq
      # Docker client tools and DDEV remain. OrbStack is the GUI-backed
      # Docker provider, declared as a Homebrew cask.
      docker-buildx
      docker-client
      docker-compose
      gnupg
      golangci-lint
      graphviz
      mackup
      marksman
      mas
      mole
      multimarkdown
      ninja
      nogon
      openai-whisper
      openjdk
      opentofu
      pam-reattach
      pkgconf
      pngpaste
      (callPackage ../../nix/promptshelf.nix { })
      sbcl
      shfmt
      zig
    ]
    ++ lib.optionals pkgs.stdenv.hostPlatform.isLinux [
      # Nix-installed programs on non-NixOS distros need locale data.
      glibcLocales
    ];
}
