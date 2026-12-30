# Git. Home Manager writes ~/.config/git/config, which Git reads before
# ~/.gitconfig, so no legacy file needs to stay around.
{
  config,
  pkgs,
  lib,
  identity,
  ...
}:

let
  # 1Password ships its signer outside the Nix store. This path is only
  # selected on hosts that use its agent (Linux uses the .deb/.rpm layout).
  opSshSign =
    if pkgs.stdenv.hostPlatform.isDarwin then
      "/Applications/1Password.app/Contents/MacOS/op-ssh-sign"
    else
      "/opt/1Password/op-ssh-sign";

  # The same public key, repeated because Git needs it as a signingkey and
  # ssh-keygen needs it in the allowed-signers list.
  #
  # The leading column is the identity ssh-keygen matches against `-I`, and Git
  # passes the commit's committer email. It therefore has to equal user.email
  # exactly, or verification fails even though the signature is valid.
  publicKey = identity.git.publicSigningKey;
  gitEmail = identity.git.email;
  sign = publicKey != "";
in
{
  programs.git = {
    enable = true;

    settings = [
      {
        user = {
          name = identity.git.name;
          email = gitEmail;
        }
        // lib.optionalAttrs sign {
          # Public key only. The private half must be available to the selected
          # agent, never in the store. Keep 1Password's existing key syntax.
          signingkey = if config.dotfiles.ssh.use1PasswordAgent then publicKey else "key::${publicKey}";
        };

        init.defaultBranch = "main";
        pull.rebase = true;
        push.autoSetupRemote = true;
        fetch.prune = true;
        rebase.autoStash = true;
        merge.conflictStyle = "zdiff3";

        alias = {
          ci = "commit";
          unstage = "restore --staged";
          amend = "commit --amend --no-edit";
          undo = "reset --soft HEAD~1";
          gone = "!git branch -vv | grep ': gone]' | awk '{print $1}' | while IFS= read -r b; do git branch -d \"$b\"; done";
        };

        core.pager = "delta";
        interactive.diffFilter = "delta --color-only";

        delta = {
          navigate = true;
          dark = true;
          line-numbers = true;
        };

        diff = {
          external = "difft";
          colorMoved = "default";
        };

        "filter \"lfs\"" = {
          clean = "git-lfs clean -- %f";
          smudge = "git-lfs smudge -- %f";
          process = "git-lfs filter-process";
          required = true;
        };
      }

      # Separate fragments: the empty string clears any helper inherited from
      # system config, then gh supplies the credential. Splitting them is what
      # keeps the reset and the helper in that order instead of merging them.
      {
        credential."https://github.com".helper = [
          ""
          "!gh auth git-credential"
        ];
      }
      {
        credential."https://gist.github.com".helper = [
          ""
          "!gh auth git-credential"
        ];
      }

      { commit.gpgsign = sign; }
    ];

    # Global ignore list (~/.config/git/ignore). `.direnv/` used to be declared
    # through programs.direnv.enableGitIntegration, but that option writes the
    # whole file, so a second entry here would collide. Declaring both keeps one
    # owner. The Claude pattern was in this machine's file before Home Manager
    # managed it, and `**/` is deliberate: the file appears at any depth.
    ignores = [
      "**/.claude/settings.local.json"
      ".direnv/"
    ];

    # Without this, `git log --show-signature` reports "No signature" even
    # though commits carry a gpgsig header: signing works, but verification has
    # no key to check against. Home Manager writes the list to
    # ~/.config/git/allowed_signers and points `gpg.ssh.allowedSignersFile` at it.
    signing = {
      format = "ssh";
      # Otherwise Home Manager uses its OpenSSH ssh-keygen, which reads the
      # normal SSH_AUTH_SOCK. Missing keys still cause signed commits to fail.
      signer = lib.mkIf config.dotfiles.ssh.use1PasswordAgent opSshSign;

      # Deliberately not `key`: that writes user.signingKey, which must stay the
      # public key from user.signingkey above, not the identity column.
      allowedSigners = if sign then "${gitEmail} namespaces=\"git\" ${publicKey}" else "";
    };

    # No programs.delta: the pager and diff filter above already select it, and
    # enabling the module as well would write a second configuration.
  };

  home.packages = [
    pkgs.git-lfs
    pkgs.delta
  ];
}
