{
  username,
  pkgs,
  nixvim,
  ...
}:

{
  imports = [
    ./modules/packages.nix
    ./modules/dev.nix
    ./modules/fish.nix
    ./modules/starship.nix
    ./modules/atuin.nix
    ./modules/mise.nix
    ./modules/direnv.nix
    ./modules/tmux.nix
    ./modules/git.nix
    ./modules/ssh.nix
    ./modules/omp.nix
    ./modules/misc.nix
  ];

  home = {
    inherit username;

    # The Home Manager release this configuration was first installed with.
    # Independent from nix-darwin's integer `system.stateVersion` and from
    # NixOS's; bump only deliberately.
    stateVersion = "27.05";

    # Prepended by Home Manager's session-variable package, which fish sources
    # from the generated config.fish. ~/.local/bin holds hand-written scripts
    # (no longer chezmoi targets).
    sessionPath = [ "$HOME/.local/bin" ];

    # EDITOR/VISUAL point at the Neovim that Home Manager installs, so they no
    # longer depend on which editor happens to be on PATH.
    sessionVariables = {
      EDITOR = "nvim";
      VISUAL = "nvim";
      # SOPS passes arbitrary decrypted temporary filenames to its editor.
      # Skip the packaged configuration before reading them, even on older
      # Nixvim revisions that lack an explicit private editing mode.
      SOPS_EDITOR = "${
        nixvim.packages.${pkgs.stdenv.hostPlatform.system}.default
      }/bin/nvim -u NONE -i NONE -n --noplugin --cmd 'set nobackup nowritebackup noundofile noswapfile history=0 clipboard= nomodeline noexrc' --cmd 'lua vim.opt.runtimepath={vim.env.VIMRUNTIME}; vim.opt.packpath={}'";
      LANG = "en_US.UTF-8";
      LC_ALL = "en_US.UTF-8";
    };
  };

  xdg.enable = true;
  programs.home-manager.enable = true;

  # Home Manager now owns ~/.config/fish/config.fish. On macOS the login shell is Nix's fish; both it and the Homebrew fallback
  # read the generated configuration through XDG_CONFIG_HOME.
  programs.fish.enable = true;
}
