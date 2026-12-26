# tmux entrypoint. Home Manager writes ~/.config/tmux/tmux.conf from ordered
# fragments: the module's own base config (order 500), this module's
# general/terminal/status fragments (order 750), the plugin blocks (order
# 1000), then extraConfig at 1500 which sources the bindings fragment.
# Catppuccin and battery read their options while loading, so they have to
# come after the fragment that declares them.
{
  lib,
  pkgs,
  ...
}:

let
  # The plugins are loaded through their rtp in the store, so their scripts are
  # not on PATH. These two are what `prefix f` and `prefix e` invoke.
  tmuxFzfOpen = ''run-shell -b "${builtins.dirOf pkgs.tmuxPlugins.tmux-fzf.rtp}/main.sh"'';

  configDir = "tmux/conf.d";

  # Hardcoded rather than derived: the module only knows this machine's
  # checkout, and there is no portable way to ask a flake store path back.
  flakeDir = "$HOME/Code/nix-dotfiles";
in
{
  programs.tmux = {
    enable = true;

    # The plugin list replaces TPM and the separate sensible plugin.
    sensibleOnTop = true;

    # Declared here instead of in the fragments so each option has exactly one
    # owner: Home Manager emits prefix/base-index/mouse/focus-events/
    # escape-time/history-limit/terminal/keys from these.
    shortcut = "a";
    terminal = "tmux-256color";
    baseIndex = 1;
    keyMode = "vi";
    mouse = true;
    focusEvents = true;
    escapeTime = 0;
    historyLimit = 100000;

    plugins = [
      pkgs.tmuxPlugins.tmux-fzf
      pkgs.tmuxPlugins.pain-control
      pkgs.tmuxPlugins.resurrect
      {
        plugin = pkgs.tmuxPlugins.continuum;
        extraConfig = ''
          set -g @continuum-restore 'on'
          set -g @continuum-save-interval '15'
        '';
      }
      pkgs.tmuxPlugins.battery
      pkgs.tmuxPlugins.catppuccin
    ];

    # Bindings come last so the user's variants win over pain-control's.
    extraConfig = ''
      source-file ~/.config/${configDir}/40-bindings.conf
    '';
  };

  xdg.configFile = {
    # Order 750: after Home Manager's base config, before the plugin blocks.
    "tmux/tmux.conf".text = lib.mkOrder 750 ''
      source-file ~/.config/${configDir}/00-general.conf
      source-file ~/.config/${configDir}/10-terminal.conf
      source-file ~/.config/${configDir}/20-status.conf
    '';

    "${configDir}/00-general.conf".text = ''
      # Options Home Manager's tmux module has no equivalent for.
      set -g set-clipboard on
      set -g renumber-windows on
    '';

    "${configDir}/10-terminal.conf".text = ''
      # True colour for the outer terminal.
      set -as terminal-overrides ",xterm-256color:RGB,tmux-256color:RGB,screen-256color:RGB"
    '';

    "${configDir}/20-status.conf".text = ''
      set -g status-position bottom
      set -g status-interval 10

      # Compact git branch for the active pane's path when available.
      set -g @tmux_git_branch '#(git -C "#{pane_current_path}" symbolic-ref --short HEAD 2>/dev/null || git -C "#{pane_current_path}" rev-parse --short HEAD 2>/dev/null)'

      # Catppuccin theme base
      set -g @catppuccin_flavour 'mocha'
      set -g @catppuccin_window_current_fill "number"
      set -g @catppuccin_window_current_text "#W"
      set -g @catppuccin_window_default_fill "number"
      set -g @catppuccin_window_default_text "#W"
      set -g @catppuccin_window_left_separator " "
      set -g @catppuccin_window_middle_separator " █"
      set -g @catppuccin_window_number_position "right"
      set -g @catppuccin_window_right_separator " "

      set -g status-left-length 40
      set -g status-right-length 140
      set -g status-left '#[fg=#89b4fa,bg=default] #S '
      set -g status-right '#[fg=#a6e3a1,bg=default]#{E:@tmux_git_branch} #[fg=#f9e2af,bg=default]#H #[fg=#89dceb,bg=default]#{battery_percentage} #[fg=#cba6f7,bg=default]%Y-%m-%d %H:%M '
    '';

    "${configDir}/40-bindings.conf".text = ''
      # Loaded after pain-control, so these variants win over its defaults.
      bind - split-window -v -c "#{pane_current_path}"
      bind | split-window -h -c "#{pane_current_path}"

      bind r source-file ~/.config/tmux/tmux.conf \; display-message "tmux.conf reloaded"

      bind h select-pane -L
      bind j select-pane -D
      bind k select-pane -U
      bind l select-pane -R

      bind -r H resize-pane -L 5
      bind -r J resize-pane -D 5
      bind -r K resize-pane -U 5
      bind -r L resize-pane -R 5

      bind g display-popup -E -w 90% -h 90% -d "#{pane_current_path}" "lazygit"
      bind f ${tmuxFzfOpen}
      bind s display-popup -E -w 80% -h 80% "tmux choose-tree -Zs"

      # Only the flake checkout has a stable path; opening the managed file
      # would land in the read-only store symlink. Everywhere else this says
      # where the file lives instead.
      bind e run-shell -b 'f="${flakeDir}/home/modules/tmux.nix"; if [ -f "$f" ]; then tmux display-popup -E -w 90% -h 90% "nvim $f"; else tmux display-message "Edit home/modules/tmux.nix in your flake checkout"; fi'
    '';
  };
}
