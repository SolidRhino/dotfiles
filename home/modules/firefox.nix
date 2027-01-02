{ firefox-darwin, betterfox }:
{
  pkgs,
  lib,
  identity,
  ...
}:
let
  # Select just the official ESR binary; do not override the rest of nixpkgs.
  firefox = (firefox-darwin.overlay pkgs pkgs).firefox-esr-bin;
  userJs = builtins.readFile "${betterfox}/user.js";
  firefoxVersion = builtins.match ''([0-9]+)\.[0-9]+\.[0-9]+esr'' firefox.version;
  betterfoxVersions = lib.filter (match: match != null) (
    map (builtins.match ''[[:space:]]*\*[[:space:]]*version: ([0-9]+)(\.[0-9]+)? ESR[[:space:]]*\*'') (
      lib.splitString "\n" (builtins.replaceStrings [ "\r" ] [ "" ] userJs)
    )
  );
  esrMajor = if firefoxVersion != null then builtins.head firefoxVersion else null;
  betterfoxMajor =
    if builtins.length betterfoxVersions == 1 then
      builtins.head (builtins.head betterfoxVersions)
    else
      null;
  compatible = esrMajor != null && esrMajor == betterfoxMajor;
  # These add-ons provide the main password manager and content blocker.
  requiredExtensions = [
    "{d634138d-c276-4fc8-924b-40a0ea21d284}"
    "uBlock0@raymondhill.net"
  ];
  # Stable Firefox add-on IDs, not per-profile UUIDs. The order here is
  # the left-to-right order of pinned add-ons in the navigation toolbar.
  pinnedExtensions = [
    "{d634138d-c276-4fc8-924b-40a0ea21d284}" # 1Password
    "uBlock0@raymondhill.net"
    "{116f2aed-395e-42cd-8bf1-1b221519911d}" # Free Game Claimer
  ];
  # Firefox's ExtensionCommon.makeWidgetId lowercases the ID and replaces
  # non-widget characters with underscores; browser actions append this suffix.
  widgetId =
    id:
    "${
      lib.toLower (builtins.replaceStrings [ "{" "}" "@" "." ] [ "_" "_" "_" "_" ] id)
    }-browser-action";
  # Use normal built-in ESR navigation controls and only declare the requested
  # extension pins. The remaining areas use Firefox defaults. This is a
  # portable layout, not a copy of a real user profile. Omit flexible springs
  # so the address bar can use the available width.
  toolbarLayout = {
    # CustomizableUI state format in the pinned Firefox ESR 153 release.
    currentVersion = 24;
    dirtyAreaCache = [ "nav-bar" ];
    placements.nav-bar = [
      "sidebar-button"
      "back-button"
      "forward-button"
      "stop-reload-button"
      "home-button"
      "vertical-spacer"
      "urlbar-container"
      "downloads-button"
      "fxa-toolbar-menu-button"
      "unified-extensions-button"
    ]
    ++ map widgetId pinnedExtensions;
  };
  checkProfile = pkgs.writeShellScript "check-firefox-profile" (
    builtins.readFile ../../nix/activation/check-firefox-profile.sh
  );
in
{
  assertions = [
    {
      assertion = compatible;
      message = "Firefox ESR ${firefox.version} and Betterfox must target the same ESR major; update the Betterfox ESR input before publishing.";
    }
  ];

  programs.firefox = {
    enable = true;
    package = firefox;
    # The unmodified Mozilla-signed app uses the normal Firefox data directory.
    configPath = "Library/Application Support/Firefox";
    # Home Manager selects the signed language pack for this exact ESR release.
    languagePacks = [ "nl" ];
    policies = {
      RequestedLocales = [
        "nl"
        "en-US"
      ];
      # A distinct name avoids collisions with Firefox's region-dependent
      # built-in Startpage engine. Use the official direct search URL.
      SearchEngines = {
        Add = [
          {
            Name = "Startpage.com";
            URLTemplate = "https://www.startpage.com/sp/search?query={searchTerms}";
            Method = "GET";
            Alias = "@sp";
          }
        ];
        Default = "Startpage.com";
        DefaultPrivate = "Startpage.com";
        Remove = [
          "Google"
          "Bing"
          "Perplexity"
          "Wikipedia"
          "Wikipedia (en)"
          "Wikipedia (nl)"
          "Startpage"
        ];
      };
      DisplayBookmarksToolbar = "never";
      # Keep the Firefox Home logo/search, without shortcuts or content feeds.
      FirefoxHome = {
        Search = true;
        TopSites = false;
        SponsoredTopSites = false;
        Highlights = false;
        Stories = false;
        SponsoredStories = false;
        Weather = false;
        Widgets.Enabled = false;
        Locked = true;
      };
      # 1Password handles these instead of Firefox's native autofill.
      AutofillAddressEnabled = false;
      AutofillCreditCardEnabled = false;
      PasswordManagerEnabled = false;
      DisableAppUpdate = true; # Nix owns browser updates.
      DisableAccounts = true; # Hide the Mozilla account UI and disable Sync.
      # Keep on-device translations available for other languages while
      # blocking the remaining built-in AI features (including future defaults).
      AIControls = {
        Default = {
          Value = "blocked";
          Locked = true;
        };
        Translations = {
          Value = "available";
          Locked = true;
        };
      };
      # Use the operating system's resolver, including its DNS or VPN settings.
      DNSOverHTTPS = {
        Enabled = false;
        Locked = true;
      };
      DisableTelemetry = true;
      DisableFirefoxStudies = true;
      OverrideFirstRunPage = "";
      UserMessaging.SkipOnboarding = true;
      # Accepting Terms of Use is a personal decision, never the public default.
      SkipTermsOfUse = identity.firefox.skipTermsOfUse or false;
      Preferences = {
        # Set, rather than lock, the saved toolbar layout on browser startup.
        # Firefox must be able to write its customization state during use.
        "browser.uiCustomization.state" = {
          Value = builtins.toJSON toolbarLayout;
          Status = "user";
        };
        # Mark both languages as understood so Firefox does not show the
        # translation icon for ordinary pages in either language. Use a user
        # preference because Firefox ignores implicit English fallback locales.
        "intl.accept_languages" = {
          Value = "nl,en-US,en";
          Status = "user";
        };
        # Prevent automatic translation and prompts even if content language
        # preferences change. The locked list is authoritative; translation
        # remains available on demand, including for other languages.
        "browser.translations.neverTranslateLanguages" = {
          Value = "nl,en";
          Status = "locked";
        };
        # Keep spelling available in both languages; Firefox can select a
        # dictionary based on the site's language or the user's choice.
        "spellchecker.dictionary" = {
          Value = "nl,en-US";
          Status = "user";
        };
        "layout.spellcheckDefault" = {
          Value = 1;
          Status = "user";
          Type = "number";
        };
        "browser.urlbar.suggest.recentsearches" = {
          Value = false;
          Status = "locked";
        };
        "browser.urlbar.suggest.engines" = {
          Value = false;
          Status = "locked";
        };
        # Disable Firefox Relay integration and prevent enabling it in the UI.
        "signon.firefoxRelay.feature" = {
          Value = "disabled";
          Status = "locked";
        };
        "browser.crashReports.unsubmittedCheck.autoSubmit2" = {
          Value = false;
          Status = "locked";
        };
        "browser.crashReports.unsubmittedCheck.enabled" = {
          Value = false;
          Status = "locked";
        };
        "browser.tabs.crashReporting.sendReport" = {
          Value = false;
          Status = "locked";
        };
      };
      # Public, portable preferences only. Use Firefox's enterprise policy
      # directly instead of importing private browser extension databases.
      # Current uBO stock defaults plus LibreWolf's documented privacy lists
      # and the Dutch regional list. Do not overwrite personal custom rules,
      # trusted sites, or extension identifiers.
      # Reapply uBO's existing privacy and list-update defaults at startup.
      # Managed user settings use string values, not JSON booleans. Leave all
      # other settings (including accessibility and cloud storage) user-owned.
      "3rdparty".Extensions."uBlock0@raymondhill.net".userSettings = [
        [
          "autoUpdate"
          "true"
        ]
        [
          "cnameUncloakEnabled"
          "true"
        ]
        [
          "hyperlinkAuditingDisabled"
          "true"
        ]
        [
          "prefetchingDisabled"
          "true"
        ]
      ];
      "3rdparty".Extensions."uBlock0@raymondhill.net".toOverwrite.filterLists = [
        "user-filters"
        "ublock-filters"
        "ublock-badware"
        "ublock-privacy"
        "ublock-unbreak"
        "ublock-quick-fixes"
        "easylist"
        "easyprivacy"
        "urlhaus-1"
        "plowe-0"
        "adguard-spyware-url"
        "curben-phishing"
        "NLD-0"
        "https://raw.githubusercontent.com/DandelionSprout/adfilt/master/LegitimateURLShortener.txt"
      ];
      # Declare the extension IDs but let Firefox select signed compatible
      # versions and apply extension security updates independently.
      # An undeclared profile add-on can be uninstalled by this policy.
      # Keep the built-in Firefox components and the explicitly managed language pack.
      ExtensionSettings = {
        "*".installation_mode = "blocked";
      }
      //
        lib.mapAttrs
          (
            id: slug:
            {
              installation_mode =
                if builtins.elem id requiredExtensions then "force_installed" else "normal_installed";
              install_url = "https://addons.mozilla.org/firefox/downloads/latest/${slug}/latest.xpi";
            }
            // lib.optionalAttrs (id != "nl-NL@dictionaries.addons.mozilla.org") {
              default_area = if builtins.elem id pinnedExtensions then "navbar" else "menupanel";
            }
          )
          {
            # English (US) is bundled by Mozilla; OpenTaal supplies Dutch.
            "nl-NL@dictionaries.addons.mozilla.org" = "woordenboek-nederlands";
            "uBlock0@raymondhill.net" = "ublock-origin";
            "{d634138d-c276-4fc8-924b-40a0ea21d284}" = "1password-x-password-manager";
            "ATBC@EasonWong" = "adaptive-tab-bar-colour";
            "sponsorBlocker@ajay.app" = "sponsorblock";
            "gdpr@cavi.au.dk" = "consent-o-matic";
            "deArrow@ajay.app" = "dearrow";
            "browser-companion@refine.sh" = "refine-grammar-checker";
            "{116f2aed-395e-42cd-8bf1-1b221519911d}" = "free-game-claime-steam-epic";
            "{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad}" = "refined-github-";
            "jid1-tfBgelm3d4bLkQ@jetpack" = "copy-as-markdown";
          };
    };
    profiles.default = {
      id = 0;
      isDefault = true;
      extraConfig = userJs;
    };
  };

  # Mozilla's unwrapped signed binary otherwise tries to write install-specific
  # mappings into Home Manager's immutable profiles.ini on first launch.
  # Shell launches and Finder/Dock launches need the same profile mode.
  launchd.agents.firefox-profile-env = {
    enable = true;
    config = {
      ProgramArguments = [
        "/bin/launchctl"
        "setenv"
        "MOZ_LEGACY_PROFILES"
        "1"
      ];
      RunAtLoad = true;
    };
  };

  home = {
    sessionVariables.MOZ_LEGACY_PROFILES = "1";

    # Check the prior generation's actual links before Home Manager can back up
    # or replace any file. The approval is independent of the generated manifest.
    activation = {
      checkFirefoxProfile = lib.hm.dag.entryBefore [ "checkLinkTargets" ] ''
        ${checkProfile} "$HOME" "''${oldGenPath:-}"
      '';
      finishFirefoxMigration = lib.hm.dag.entryAfter [ "linkGeneration" ] ''
        approval="$HOME/.config/dotfiles/firefox-profile-migration-approved"
        if [ -f "$approval" ] && [ ! -L "$approval" ]; then
          run rm -- "$approval"
        fi
      '';
    };

    # Read-only diagnostics use this generated manifest rather than guessing the
    # installed version from Homebrew or launching a browser session.
    file.".config/dotfiles/firefox.json".text = builtins.toJSON {
      inherit (firefox) version;
      inherit esrMajor betterfoxMajor;
    };
  };
}
