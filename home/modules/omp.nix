# omp (oh-my-pi), the coding agent. Upstream's prebuilt stable-release flake
# provides the Home Manager module and a writable copy of the agent config:
# omp locks and atomically rewrites it at runtime, so a store symlink fails.
# The historical `omp-nix` input name is kept for compatibility with the
# update group and module arguments.
#
# Keep `programs.omp.package` at the upstream prebuilt release default rather
# than rebuilding the source package; Nix owns version updates.
#
# Everything under `settings` is data, not wiring. Every key was checked against
# `omp config list --json` and every value against omp's own reader, so this
# reproduces the config omp had written itself at ~/.omp/agent/config.yml.
# Keys omp owns at runtime (onboarding, `/settings`) are intentionally absent:
# `settings` rewrites the file on each switch, so anything listed here is
# overwritten rather than merged.
{
  omp-nix,
  mcp-nixos,
  pkgs,
  ...
}:

{
  imports = [ omp-nix.homeManagerModules.default ];

  # The repo-local .omp/mcp.json launches this executable directly on PATH.
  # The upstream package factory leaves the global Python package set intact.
  home.packages = [ (mcp-nixos.lib.mkMcpNixos { inherit pkgs; }) ];

  programs.omp = {
    enable = true;

    settings = {
      symbolPreset = "nerd";

      theme.dark = "dark-catppuccin";
      setupVersion = 3;

      statusLine = {
        preset = "default";
        separator = "powerline-thin";
        sessionAccent = true;
        transparent = false;
        compactThinkingLevel = false;
        showHookStatus = true;
      };

      terminal.showProgress = false;
      hideThinkingBlock = false;

      tier = {
        openai = "none";
        subagent = "inherit";
      };

      personality = "default";

      advisor = {
        enabled = true;
        syncBacklog = "3";
      };

      stt = {
        enabled = true;
        submitTrigger = "never";
      };

      contextPromotion.enabled = true;

      compaction = {
        enabled = true;
        handoffSaveToDisk = false;
        methodOrder = [
          "snapcompact"
          "remote"
          "soft"
        ];
      };

      memory.backend = "mnemopi";

      mnemopi = {
        embeddingVariant = "multilingual";
        enhancedRecall = true;
        polyphonicRecall = true;
        proactiveLinking = true;
        scoping = "per-project-tagged";
        recallRelevance = "auto";
      };

      checkpoint.enabled = true;
      github.enabled = true;

      task = {
        eager = "default";
        enableLsp = false;
        isolation = {
          merge = "patch";
          enabled = true;
        };
        agentAdvisor.task = "on";
      };

      speech.enabled = false;

      # omp coerces a bare YAML `on` to this enum; quoting it keeps the intent
      # readable and survives a YAML 1.1 reader that would turn it into `true`.
      secrets.enabled = "on";

      modelRoles = {
        default = "ollama-cloud/deepseek-v4.1-flash";
        advisor = "openai-codex/gpt-6.2-sol:auto";
        judge = "ollama-cloud/clef:27b";
        vision = "ollama/gemma4:cloud";
        commit = "ollama-cloud/gpt-oss:20b:auto";
        smol = "ollama-cloud/beam:auto";
        plan = "openai-codex/gpt-6.2-sol:auto";
        slow = "openai-codex/gpt-6.3-astra:auto";
      };

      defaultThinkingLevel = "auto";

      disabledProviders = [
        "claude-plugins"
        "claude"
        "opencode"
        "codex"
      ];

      browser.headless = true;
      images.describeForTextModels = true;
      colorBlindMode = false;

      composer = {
        shape = "band";
        tokenRate = false;
        providerIcon = false;
      };

      isolation.backend = "auto";
      # OMP ignores self-updates under Nix; the lockfile owns the version.
      update.auto = false;
      disabledExtensions = [ ];

      edit.mode = "sloppy";

      lsp = {
        lazy = true;
        shared = true;
      };

      plan.autosave = true;

      # Order matters: this is the cycle omp walks through.
      cycleOrder = [
        "default"
        "smol"
        "slow"
      ];

      # Keep automatic tool-issue reporting and its consent disabled.
      dev = {
        autoqa = false;
        autoqaConsent = "denied";
      };
    };
  };
}
