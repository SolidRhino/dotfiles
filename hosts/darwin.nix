{
  pkgs,
  username,
  ...
}:

{
  imports = [
    ../modules/darwin/homebrew.nix
    ../modules/darwin/setapp.nix
  ];

  nixpkgs.hostPlatform = "aarch64-darwin";

  # Determinate Nix owns /etc/nix/nix.conf, the daemon and the Nix upgrade
  # path. Letting nix-darwin manage Nix as well aborts activation on purpose,
  # so Nix stays Determinate's job and nix-darwin handles everything else.
  nix.enable = false;

  system = {
    # Required by options that write per-user defaults (system.defaults.*,
    # homebrew.*, programs.mas.*).
    primaryUser = username;

    # First nix-darwin release this machine is pinned to. Bump only deliberately.
    stateVersion = 7;
  };

  # Declared so Home Manager can read name/home. Not listed in
  # users.knownUsers, so nix-darwin never creates or deletes the account.
  users.users.${username} = {
    name = username;
    home = "/Users/${username}";
  };

  # The login shell is Nix's fish, registered below. Registering it here is what
  # makes `/etc/shells` and the system profile agree: `environment.shells` only
  # writes the allowed-shells list, so the package has to be in
  # `systemPackages` too or the list would name a path that does not exist.
  #
  # The account's UserShell is set with `chsh` by hand rather than through
  # `users.users.*.shell`, because that write happens inside the activation
  # block guarded by `users.knownUsers`, which is empty on purpose (see below).
  #
  # `programs.fish.enable` is deliberately NOT set: nixpkgs' fish resolves
  # `$__fish_sysconf_dir` to its own store `etc/fish`, so the `/etc/fish` that
  # option writes would never be read. Home Manager owns
  # `~/.config/fish/config.fish`, which fish does read through XDG_CONFIG_HOME.
  environment.shells = [ pkgs.fish ];
  environment.systemPackages = [ pkgs.fish ];

  # Replaces the old setup script. reattach pulls in pam_reattach from
  # nixpkgs, which is what makes Touch ID work inside tmux.
  security.pam.services.sudo_local = {
    enable = true;
    touchIdAuth = true;
    reattach = true;
  };
}
