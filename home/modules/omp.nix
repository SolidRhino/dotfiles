# omp (oh-my-pi), the coding agent. The Home Manager module — the option
# declarations and the copy-not-symlink activation step — lives in the `omp-nix`
# flake next to the binary it configures: omp takes an flock sidecar beside its
# config and rewrites it atomically, which is a property of that binary, not of
# this repo. See `github:SolidRhino/omp-nix/modules/home-manager.nix`.
#
# `programs.omp.package` keeps its default from `omp-nix`: its prebuilt binary.
# That default matters, so do not override it with a nixpkgs attribute — nixpkgs
# builds omp from Rust + Swift source and lags, and upstream publishes no cache,
# so a source build costs minutes per switch.
#
# Everything under `settings` is data, not wiring. Every key was checked against
# `omp config list --json` and every value against omp's own reader, so this
# reproduces the config omp had written itself at ~/.omp/agent/config.yml.
# Keys omp owns at runtime (onboarding, `/settings`) are intentionally absent:
# `settings` rewrites the file on each switch, so anything listed here is
# overwritten rather than merged.
{ omp-nix, ... }:

{
  imports = [ omp-nix.homeManagerModules.default ];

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
      update.auto = true;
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

      dev.autoqaConsent = "granted";
    };
  };
}
