#!/usr/bin/env python3
"""Exercise the signed ESR and real macOS policy reader on disposable CI only."""

from contextlib import contextmanager
import json
import os
from pathlib import Path
import plistlib
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time

DOMAIN = "org.mozilla.firefox"
IMPORT_DOMAIN = DOMAIN + ".plist"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Marionette:
    """Minimal length-prefixed Marionette v3 client; no extra dependency."""

    def __init__(self, sock):
        self.sock = sock
        self.stream = sock.makefile("rb")
        self.sequence = 0
        hello = self.receive()
        require(hello.get("marionetteProtocol") == 3, f"Unexpected protocol: {hello}")

    def receive(self):
        size = bytearray()
        while (char := self.stream.read(1)) != b":":
            require(char and char.isdigit() and len(size) < 9, "Invalid Marionette frame")
            size.extend(char)
        length = int(size)
        require(length <= 10_000_000, "Oversize Marionette frame")
        data = self.stream.read(length)
        require(len(data) == length, "Truncated Marionette frame")
        return json.loads(data)

    def command(self, name, params):
        self.sequence += 1
        data = json.dumps([0, self.sequence, name, params]).encode()
        self.sock.sendall(str(len(data)).encode() + b":" + data)
        kind, seq, error, result = self.receive()
        require(kind == 1 and seq == self.sequence, "Unexpected Marionette response")
        require(not error, f"{name}: {error}")
        return result

    def close(self):
        self.stream.close()
        self.sock.close()


PROBE = r"""
const done = arguments[arguments.length - 1];
(async () => {
  const { AddonManager } = ChromeUtils.importESModule("resource://gre/modules/AddonManager.sys.mjs");
  // ESR uses the same exported SearchService module as the SearchEngines
  // enterprise policy; the former Services.search singleton is absent.
  const { SearchService } = ChromeUtils.importESModule("moz-src:///toolkit/components/search/SearchService.sys.mjs");
  const { TranslationsParent } = ChromeUtils.importESModule("resource://gre/actors/TranslationsParent.sys.mjs");
  const { TranslationsFeature } = ChromeUtils.importESModule("chrome://global/content/translations/TranslationsFeature.sys.mjs");
  const { TranslationsUtils } = ChromeUtils.importESModule("chrome://global/content/translations/TranslationsUtils.mjs");
  const understood = [...TranslationsParent.getWebContentLanguages()];
  const excluded = ["nl", "nl-NL", "nl-BE", "en", "en-US", "en-GB"];
  const other = ["fr", "de", "es"];
  const search = await SearchService.getDefault();
  const privateSearch = await SearchService.getDefaultPrivate();
  const langpack = await AddonManager.getAddonByID("langpack-nl@firefox.mozilla.org");
  const prefixes = ["Enterprise Policies", "PolicySchemaValidator", "Policies",
    "WindowsGPOParser", "Enterprise Policies Child", "BookmarksPolicies",
    "ProxyPolicies", "WebsiteFilter Policy", "macOSPoliciesParser"];
  const { PolicyFailures } = ChromeUtils.importESModule("resource://gre/modules/PoliciesHelpers.sys.mjs");
  const events = Cc["@mozilla.org/consoleAPI-storage;1"]
    .getService(Ci.nsIConsoleAPIStorage).getEvents();
  // Match ESR about:policies (which includes all events under these prefixes,
  // not just the error level), plus recorded failures absent from the log.
  const errors = [...new Set([
    ...events.filter(e => prefixes.includes(e.prefix)).map(e => String(e.arguments[0])),
    ...Object.values(PolicyFailures.getAll()).flat().map(String),
  ])];
  const { CustomizableUI } = ChromeUtils.importESModule("moz-src:///browser/components/customizableui/CustomizableUI.sys.mjs");
  const { ExtensionCommon } = ChromeUtils.importESModule("resource://gre/modules/ExtensionCommon.sys.mjs");
  const pinIds = ["{d634138d-c276-4fc8-924b-40a0ea21d284}", "uBlock0@raymondhill.net",
    "{116f2aed-395e-42cd-8bf1-1b221519911d}"];
  const pinWidgets = pinIds.map(id => ExtensionCommon.makeWidgetId(id) + "-browser-action");
  const nav = CustomizableUI.getWidgetIdsInArea(CustomizableUI.AREA_NAVBAR);
  const navbarExtensions = nav.filter(id => id.endsWith("-browser-action"));
  const newTabPrefs = {
    showSearch: true,
    "feeds.topsites": false,
    showSponsoredTopSites: false,
    "feeds.section.highlights": false,
    "feeds.section.topstories": false,
    showSponsored: false,
    showWeather: false,
    "widgets.weather.enabled": false,
    "widgets.enabled": false,
  };
  const newTabLayout = Object.entries(newTabPrefs).every(([suffix, value]) => {
    const name = "browser.newtabpage.activity-stream." + suffix;
    return Services.prefs.prefIsLocked(name) && Services.prefs.getBoolPref(name) === value;
  });
  const pinnedAddons = await Promise.all(pinIds.map(id => AddonManager.getAddonByID(id)));
  const workflowAddonIds = ["{a4c4eda4-fb84-4a84-b4a1-f7c1cbf2a1ad}",
    "{d7742d87-e61d-4b78-b8a1-b469842139fa}", "jid1-tfBgelm3d4bLkQ@jetpack"];
  const workflowAddons = await Promise.all(workflowAddonIds.map(id => AddonManager.getAddonByID(id)));
  const win = Services.wm.getMostRecentWindow("navigator:browser");
  const accountButton = win?.document.getElementById("fxa-toolbar-menu-button");
  return {
    active: Services.policies.status === Services.policies.ACTIVE,
    policies: Object.keys(Services.policies.getActivePolicies() || {}),
    errors,
    search: search?.name, privateSearch: privateSearch?.name,
    requested: Array.from(Services.locale.requestedLocales),
    locale: Services.locale.appLocaleAsBCP47,
    langpack: !!langpack?.isActive,
    telemetryLocked: Services.prefs.prefIsLocked("datareporting.healthreport.uploadEnabled") &&
      !Services.prefs.getBoolPref("datareporting.healthreport.uploadEnabled"),
    relayLocked: Services.prefs.prefIsLocked("signon.firefoxRelay.feature") &&
      Services.prefs.getStringPref("signon.firefoxRelay.feature") === "disabled",
    accountsLocked: Services.prefs.prefIsLocked("identity.fxaccounts.enabled") &&
      !Services.prefs.getBoolPref("identity.fxaccounts.enabled"),
    accountHidden: win?.document.documentElement.getAttribute("fxadisabled") === "true" &&
      (!accountButton || win.getComputedStyle(accountButton).display === "none"),
    newTabLayout,
    toolbarOrder: JSON.stringify(navbarExtensions) === JSON.stringify(pinWidgets),
    noFlexibleSpaces: !nav.some(id => id.startsWith("customizableui-special-spring")),
    pinnedAddonsActive: pinnedAddons.every(addon => !!addon?.isActive),
    workflowAddonsActive: workflowAddons.every(addon => !!addon?.isActive),
    systemDnsLocked: Services.prefs.prefIsLocked("network.trr.mode") &&
      Services.prefs.getIntPref("network.trr.mode") === 5,
    aiControlsLocked: Services.prefs.prefIsLocked("browser.ai.control.default") &&
      Services.prefs.getStringPref("browser.ai.control.default") === "blocked" &&
      Services.prefs.prefIsLocked("browser.ai.control.translations") &&
      Services.prefs.getStringPref("browser.ai.control.translations") === "available" &&
      Services.prefs.prefIsLocked("browser.translations.enable") &&
      TranslationsFeature.isEnabled &&
      Services.prefs.prefIsLocked("browser.ml.chat.enabled") &&
      !Services.prefs.getBoolPref("browser.ml.chat.enabled"),
    extensionAllowlist: Services.policies.getActivePolicies().ExtensionSettings?.["*"]?.installation_mode === "blocked" &&
      !Services.policies.isAllowed("installTemporaryAddon") &&
      ["{d634138d-c276-4fc8-924b-40a0ea21d284}", "uBlock0@raymondhill.net"].every(id =>
        !Services.policies.isAllowed("disable-extension:" + id) &&
        !Services.policies.isAllowed("uninstall-extension:" + id)),
    translationExclusionsLocked:
      Services.prefs.prefIsLocked("browser.translations.neverTranslateLanguages") &&
      Services.prefs.getStringPref("browser.translations.neverTranslateLanguages") === "nl,en",
    understoodLanguages: excluded.every(lang =>
      understood.some(known => TranslationsUtils.langTagsMatch(known, lang))),
    excludedLanguages: excluded.every(lang => TranslationsParent.shouldNeverTranslateLanguage(lang)) &&
      other.every(lang => !TranslationsParent.shouldNeverTranslateLanguage(lang)),
    profile: Services.dirsvc.get("ProfD", Ci.nsIFile).path,
  };
})().then(done, e => done({exception: String(e), stack: e.stack}));
"""


def run_browser(app, profile, port, log, expected):
    env = dict(os.environ, MOZ_HEADLESS="1", MOZ_LEGACY_PROFILES="1", MOZ_REMOTE_ALLOW_SYSTEM_ACCESS="1")
    with log.open("wb") as output:
        proc = subprocess.Popen(
            [str(app / "Contents/MacOS/firefox"), "--headless", "--no-remote", "--profile",
             str(profile), "--marionette", "--remote-allow-system-access", "about:blank"],
            env=env, stdout=output, stderr=subprocess.STDOUT, start_new_session=True,
        )
        client = None
        try:
            deadline = time.monotonic() + 90
            while True:
                require(proc.poll() is None, "Firefox exited before Marionette was ready")
                require(time.monotonic() < deadline, "Firefox Marionette startup timed out")
                try:
                    conn = socket.create_connection(("127.0.0.1", port), timeout=1)
                    conn.settimeout(45)
                    try:
                        client = Marionette(conn)
                    except Exception:
                        conn.close()
                        raise
                    break
                except (ConnectionRefusedError, TimeoutError):
                    time.sleep(1)
            client.command("WebDriver:NewSession", {"acceptInsecureCerts": False})
            client.command("Marionette:SetContext", {"value": "chrome"})
            client.command("WebDriver:SetTimeouts", {"script": 30000})
            deadline = time.monotonic() + 180
            while True:
                result = client.command("WebDriver:ExecuteAsyncScript", {
                    "script": PROBE, "args": [], "sandbox": "system", "newSandbox": True,
                })["value"]
                require("exception" not in result, f"Browser probe failed: {result}")
                require(Path(result["profile"]).resolve() == profile.resolve(), "Firefox used the wrong profile")
                require(result["active"], "Firefox did not activate enterprise policies")
                require(expected <= set(result["policies"]), f"Missing policies: {expected - set(result['policies'])}")
                require(not result["errors"], f"Enterprise policy errors: {result['errors']}")
                require(result["telemetryLocked"] and result["relayLocked"], "Expected locked preferences not enforced")
                require(result["accountsLocked"], "Mozilla account policy is not locked")
                require(result["systemDnsLocked"], "Firefox DNS over HTTPS is not locked off")
                require(result["aiControlsLocked"], "AI controls or local translation exception not enforced")
                require(result["newTabLayout"], "Firefox Home layout policy is not enforced")
                require(result["translationExclusionsLocked"] and result["excludedLanguages"],
                        "English/Dutch translation exclusions are not enforced")
                require(result["understoodLanguages"], "Firefox does not recognize English and Dutch as understood")
                if (result["search"] == result["privateSearch"] == "Startpage.com"
                        and result["requested"][:2] == ["nl", "en-US"]
                        and result["langpack"] and result["accountHidden"]
                        and result["toolbarOrder"] and result["noFlexibleSpaces"]
                        and result["pinnedAddonsActive"] and result["workflowAddonsActive"]
                        and result["extensionAllowlist"]):
                    client.command("Marionette:Quit", {"flags": ["eAttemptQuit"]})
                    require(proc.wait(timeout=20) == 0, "Firefox did not shut down cleanly")
                    return result
                require(time.monotonic() < deadline, f"Search/locale/account/toolbar/extension policy did not settle: {result}")
                time.sleep(3)
        finally:
            if client:
                client.close()
            # Never signal an unrelated browser process. Only this process group.
            if proc.poll() is None:
                os.killpg(proc.pid, signal.SIGTERM)
                try:
                    proc.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    os.killpg(proc.pid, signal.SIGKILL)
                    proc.wait(timeout=10)


def defaults(*args, **kwargs):
    return subprocess.run(["/usr/bin/defaults", *args], timeout=15, **kwargs)


@contextmanager
def temporary_policies(plist):
    """Preserve the primary failure, even if a partial import needs cleanup."""
    imported = False
    try:
        defaults("import", IMPORT_DOMAIN, str(plist), check=True)
        imported = True
        yield
    except BaseException:
        try:
            # An unsuccessful import may have partially created the domain.
            if imported or defaults("read", DOMAIN, stdout=subprocess.DEVNULL,
                                    stderr=subprocess.DEVNULL).returncode == 0:
                defaults("delete", DOMAIN, check=True)
        except (OSError, subprocess.SubprocessError) as error:
            print(f"Firefox policy cleanup also failed: {error}", file=sys.stderr)
        raise
    else:
        # Cleanup failure must still fail an otherwise successful smoke test.
        defaults("delete", DOMAIN, check=True)


def main(generation):
    # CFPreferences is per macOS account, not per Firefox profile. Never run
    # this part locally or on a self-hosted runner, even with a temp HOME.
    require(sys.platform == "darwin" and os.getenv("GITHUB_ACTIONS") == "true"
            and os.getenv("RUNNER_ENVIRONMENT") == "github-hosted",
            "Firefox runtime test is restricted to ephemeral GitHub-hosted macOS runners")
    require(defaults("read", DOMAIN, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0,
            "Refusing to overwrite an existing Firefox defaults domain")
    require(subprocess.run(["/usr/bin/pgrep", "-x", "firefox"], stdout=subprocess.DEVNULL,
                           stderr=subprocess.DEVNULL).returncode == 1,
            "Refusing to run alongside another Firefox process")
    app = generation / "home-path/Applications/Firefox.app"
    profile_js = generation / "home-files/Library/Application Support/Firefox/Profiles/default/user.js"
    matches = set(re.findall(r"/nix/store/[a-z0-9]+-org\.mozilla\.firefox\.plist\.plist",
                             (generation / "activate").read_text()))
    require(len(matches) == 1, "Expected one generated macOS policy plist")
    plist = Path(matches.pop())
    with plist.open("rb") as f:
        policy = plistlib.load(f)
    expected = set(policy) - {"EnterprisePoliciesEnabled"}
    require(policy.get("EnterprisePoliciesEnabled") is True, "Generated policies are not enabled")

    with tempfile.TemporaryDirectory(prefix="dotfiles-firefox-runtime-") as temp:
        scratch = Path(temp)
        profile = scratch / "profile"
        profile.mkdir()
        shutil.copyfile(profile_js, profile / "user.js")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        with (profile / "user.js").open("a") as f:
            f.write(f'\nuser_pref("marionette.port", {port});\n')
        log = scratch / "firefox.log"
        try:
            # Match Home Manager's real native user-domain import, but do not
            # activate the generation or modify the signed application bundle.
            with temporary_policies(plist):
                result = run_browser(app, profile, port, log, expected)
                if result["locale"] != "nl":
                    # A freshly installed language pack can require a clean restart.
                    result = run_browser(app, profile, port, log, expected)
                require(result["locale"] == "nl", f"Dutch did not become the active locale: {result}")
            print("Firefox runtime: enterprise policies active without errors; Startpage.com default for normal and private search; Dutch locale active")
        except Exception:
            if log.exists():
                print(log.read_text(errors="replace")[-16000:], file=sys.stderr)
            raise


if __name__ == "__main__":
    main(Path(sys.argv[1]))
