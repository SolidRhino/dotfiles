# Prompt and directory jumping. Both programs integrate with fish through their
# own Home Manager modules, which Home Manager's fish config.fish sources.
_:

let
  # Parsed at evaluation time so the TOML structure (tables, palette, the
  # "$schema" key) survives without hand-transcription into Nix.
  starshipToml = fromTOML (builtins.readFile ../files/starship.toml);
in
{
  programs.starship = {
    enable = true;
    enableFishIntegration = true;
    settings = starshipToml;
  };

  programs.zoxide = {
    enable = true;
    enableFishIntegration = true;

    # --cmd cd keeps the previous behaviour: there is no `z`, `cd` itself does
    # the smart jumping.
    options = [ "--cmd cd" ];
  };
}
