# Evaluate the real Home Manager modules with disposable non-secret identity data.
{
  pkgs,
  home-manager,
}:
let
  inherit (pkgs) lib;
  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;
  key = "ssh-ed25519 AAAATESTONLY public-fixture";
  identity = {
    git = {
      name = "Example CI";
      email = "ci@example.invalid";
      publicSigningKey = key;
    };
    sshHosts.example = "example-user";
  };
  evaluate =
    signingKey: extraModule:
    (home-manager.lib.homeManagerConfiguration {
      inherit pkgs;
      extraSpecialArgs.identity = identity // {
        git = identity.git // {
          publicSigningKey = signingKey;
        };
      };
      modules = [
        ../home/modules/ssh.nix
        ../home/modules/git.nix
        {
          home = {
            username = "dotfiles-ci";
            homeDirectory = if isDarwin then "/Users/dotfiles-ci" else "/home/dotfiles-ci";
            stateVersion = "27.05";
          };
          xdg.enable = true;
        }
        extraModule
      ];
    }).config;

  default = evaluate key { };
  unsigned = evaluate "" { };
  optedIn = evaluate key { dotfiles.ssh.use1PasswordAgent = true; };
  ssh = c: c.home.file.".ssh/config".text;
  git = c: c.xdg.configFile."git/config".text;
  macAgent = "\"~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock\"";
  linuxAgent = "~/.1password/agent.sock";
  macSigner = "/Applications/1Password.app/Contents/MacOS/op-ssh-sign";
  linuxSigner = "/opt/1Password/op-ssh-sign";
  nativeSigner = lib.getExe' pkgs.openssh "ssh-keygen";
  contains = needle: haystack: lib.hasInfix (builtins.unsafeDiscardStringContext needle) haystack;
  assertSigned =
    c: expectedKey: expectedSigner:
    assert contains "gpgsign = true" (git c);
    assert contains "signingkey = \"${expectedKey}\"" (git c);
    assert contains "program = \"${expectedSigner}\"" (git c);
    assert
      c.xdg.configFile."git/allowed_signers".text == ''ci@example.invalid namespaces="git" ${key}'';
    assert contains "allowedSignersFile" (git c);
    true;
in
assert contains "Host example" (ssh default) && contains "User example-user" (ssh default);
assert contains "gpgsign = false" (git unsigned);
assert !(contains "allowedSignersFile" (git unsigned));
assert
  if isDarwin then
    contains "IdentityAgent ${macAgent}" (ssh default) && assertSigned default key macSigner
  else
    assert !(contains "IdentityAgent" (ssh default));
    assert assertSigned default "key::${key}" nativeSigner;
    assert contains "IdentityAgent ${linuxAgent}" (ssh optedIn);
    assert assertSigned optedIn key linuxSigner;
    true;
pkgs.runCommand "ssh-git-portability" { } "touch $out"
