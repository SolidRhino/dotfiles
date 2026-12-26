# Shell history. `settings` writes ~/.config/atuin/config.toml; the login
# session itself stays mutable app state under ~/.local/share/atuin.
_:

{
  programs.atuin = {
    enable = true;
    enableFishIntegration = true;

    settings = {
      sync = {
        auto_sync = true;
        sync_frequency = "5m";
      };
      history.filter_mode = "host";
      keys.dialect = "uk";
    };
  };
}
