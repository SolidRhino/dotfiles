{
  description = "Declarative dotfiles: nix-darwin, home-manager, NixOS";

  inputs = {
    # One nixpkgs for every platform: nixos-unstable carries the aarch64-darwin
    # package set too, so the Mac, Linux desktops and the NixOS server share a
    # single pin and one flake.lock.
    #
    # Unstable means nix-darwin and home-manager must track their `master`
    # branches; nix-darwin asserts that its release matches nixpkgs' release,
    # and master is the only branch that follows unstable (currently 27.05).
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

    # Compose flake outputs while using the shared nixpkgs library.
    flake-parts = {
      url = "github:hercules-ci/flake-parts";
      inputs.nixpkgs-lib.follows = "nixpkgs";
    };

    # Development-only hooks. Upstream has no release tags; lock its revision
    # with the other foundation inputs and use our single nixpkgs package set.
    git-hooks = {
      url = "github:cachix/git-hooks.nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Install and pin the Homebrew implementation; nix-darwin owns packages.
    nix-homebrew.url = "github:zhaofengli/nix-homebrew";

    # All Homebrew taps are source inputs, not executable flakes.
    brew-tap-core = {
      url = "github:Homebrew/homebrew-core";
      flake = false;
    };
    brew-tap-cask = {
      url = "github:Homebrew/homebrew-cask";
      flake = false;
    };
    brew-tap-pvetui = {
      url = "github:devnullvoid/homebrew-pvetui";
      flake = false;
    };
    brew-tap-snip = {
      url = "github:edouard-claude/homebrew-tap";
      flake = false;
    };
    brew-tap-fuse-t = {
      url = "github:macos-fuse-t/homebrew-cask";
      flake = false;
    };
    brew-tap-rar = {
      url = "github:ustinka/homebrew-rar";
      flake = false;
    };
    brew-tap-setapp = {
      url = "github:maximlevey/homebrew-tap";
      flake = false;
    };
    brew-tap-flux-markdown = {
      url = "github:xykong/homebrew-tap";
      flake = false;
    };

    home-manager = {
      url = "github:nix-community/home-manager/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    nix-darwin = {
      url = "github:nix-darwin/nix-darwin/master";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Use upstream's prebuilt stable-release flake, not its source-build branch.
    # Keep the input name to preserve the OMP update group and public modules.
    # `follows` keeps this repo on one modern nixpkgs pin.
    omp-nix = {
      url = "github:can1357/oh-my-pi/nix-release";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Stable MCP-NixOS release. Its scoped package factory upgrades FastMCP
    # only for this server, not other Python packages in the shared package set.
    mcp-nixos = {
      url = "github:utensils/mcp-nixos/v3.2.2";
      inputs.nixpkgs.follows = "nixpkgs";
      inputs.flake-parts.follows = "flake-parts";
    };

    # Use the maintained editor configuration rather than a second plain Neovim.
    # Its optional Refine integration only activates on Macs with Refine installed.
    nixvim = {
      url = "github:SolidRhino/nixvim";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Resolve stable Marketplace extensions against the pinned VS Code cask.
    nix4vscode = {
      url = "github:nix-community/nix4vscode";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Mozilla's signed macOS binary, with the matching ESR user.js pinned separately.
    firefox-darwin = {
      url = "github:bandithedoge/nixpkgs-firefox-darwin";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    betterfox = {
      url = "github:yokoffing/Betterfox/esr153";
      flake = false;
    };

    # Claude Code as Anthropic's prebuilt native binary (Bun single-file
    # executable), refreshed hourly by that flake's own CI. nixpkgs ships
    # claude-code too, but its updates trail Anthropic's release channel by
    # weeks. Its own `packages` import nixpkgs with `allowUnfree = true`, so
    # using them needs no unfree setting here; `follows` shares our pin.
    claude-code-nix = {
      url = "github:sadjow/claude-code-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    inputs:
    inputs.flake-parts.lib.mkFlake { inherit inputs; } {
      systems = [
        "aarch64-darwin"
        "x86_64-linux"
        "aarch64-linux"
      ];

      imports = [
        inputs.git-hooks.flakeModule
        ./flake/configurations.nix
        ./flake/development.nix
      ];
    };
}
