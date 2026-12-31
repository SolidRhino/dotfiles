# SSH client config. Only ~/.ssh/config is managed; keys, known_hosts and the
# agent socket stay untouched.
{
  config,
  lib,
  pkgs,
  identity,
  ...
}:

{
  options.dotfiles.ssh.use1PasswordAgent = lib.mkOption {
    type = lib.types.bool;
    default = pkgs.stdenv.hostPlatform.isDarwin;
    description = "Use the externally installed 1Password SSH agent and Git SSH signer.";
  };

  config.programs.ssh = {
    enable = true;

    # The old defaults added ControlPath and HashKnownHosts entries that this
    # machine never had. Declaring only what was there keeps the file honest.
    enableDefaultConfig = false;

    settings =
      lib.optionalAttrs config.dotfiles.ssh.use1PasswordAgent {
        "*" = {
          IdentityAgent =
            if pkgs.stdenv.hostPlatform.isDarwin then
              "\"~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock\""
            else
              "~/.1password/agent.sock";
        };
      }
      // builtins.mapAttrs (_: user: { User = user; }) identity.sshHosts;
  };
}
