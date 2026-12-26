# Runtime versions. Nix ships the mise binary; mise still picks the per-project
# and per-directory toolchains. `mutableSettings` stays false, so global tool
# requests go through this file and `mise use --global` would collide.
{ pkgs, lib, ... }:

{
  programs.mise = {
    enable = true;
    enableFishIntegration = true;

    globalConfig = {
      settings = {
        pypi.uvx = true;
        ruby.compile = false;

        # Nix owns the binary; self-update would replace a store path.
        self_update.auto = false;
      };

      # Versioning policy: "latest" for fast-moving developer tooling, "lts" for
      # runtimes with broad ecosystem support, a major version to track the
      # newest stable line without full-pin churn. `mise install` is run by hand
      # on a new machine; activation never installs runtimes.
      tools = {
        go = "latest";
        node = "lts";
        ruby = "4";
        uv = "latest";
        python = "latest";
        bun = "latest";
      }
      // lib.optionalAttrs pkgs.stdenv.hostPlatform.isDarwin {
        "npm:@smithery/cli" = "latest";
        # Compiler rather than a language server; keep its mise version policy.
        "npm:typescript" = "latest";
        "gem:ruby-lsp" = "latest";
        "pipx:basic-memory" = "latest";
      };
    };
  };
}
