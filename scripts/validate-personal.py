# Validate and canonicalize non-secret personal data before Nix evaluation.
import json
from pathlib import Path
import re
import subprocess
import sys

path, repo = (Path(p).resolve() for p in sys.argv[1:3])
def require(condition, message):
    if not condition:
        sys.exit("Personal configuration: " + message)

def clean(value):
    return isinstance(value, str) and bool(value.strip()) and not any(ord(c) < 32 or ord(c) == 127 for c in value)

require(not path.is_relative_to(repo), "keep the file outside the Git checkout")
require(path.stat().st_mode & 0o077 == 0, "file must be readable only by its owner (chmod 600)")
try:
    data = json.loads(path.read_text())
    require(isinstance(data, dict), "expected a JSON object")
    # Unversioned configurations from before schema tracking are version 1.
    # Reject future versions rather than silently dropping fields or guessing.
    data.setdefault("schemaVersion", 1)
    require(type(data["schemaVersion"]) is int and data["schemaVersion"] == 1,
            "unsupported schemaVersion (expected integer 1)")
    required = {"schemaVersion", "profile", "username", "hostname", "git", "sshHosts", "homebrew"}
    require(required <= set(data) <= required | {"firefox"}, "unexpected or missing fields")
    if "firefox" in data:
        firefox = data["firefox"]
        require(isinstance(firefox, dict) and set(firefox) == {"skipTermsOfUse"}
                and type(firefox["skipTermsOfUse"]) is bool, "Firefox skipTermsOfUse must be an explicit boolean")
    require(data["profile"] == "personal", "set profile to personal; the example is not activatable")
    require(data["username"] == sys.argv[3] and data["username"] != "dotfiles-ci", "username must match the current user")
    require(isinstance(data["hostname"], str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]*", data["hostname"]) and data["hostname"] != "dotfiles-ci", "invalid real hostname")
    if sys.argv[4] == "Darwin":
        require(data["hostname"] == subprocess.check_output(["scutil", "--get", "LocalHostName"], text=True).strip(), "hostname must match LocalHostName")
    git = data["git"]
    require(set(git) == {"name", "email", "publicSigningKey"} and clean(git["name"]) and clean(git["email"]), "invalid Git identity")
    key = git["publicSigningKey"]
    require(key == "" or isinstance(key, str) and re.fullmatch(r"(?:ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(?:256|384|521)) [A-Za-z0-9+/=]+", key), "only public SSH signing keys are allowed")
    require(isinstance(data["sshHosts"], dict) and all(clean(k) and clean(v) and k != "*" for k, v in data["sshHosts"].items()), "invalid SSH aliases")
    brew = data["homebrew"]
    require(set(brew) == {"casks", "setappApps", "masApps"}, "explicit app inventories required")
    for key in ("casks", "setappApps"):
        values = brew[key]
        require(isinstance(values, list) and all(clean(v) for v in values) and len(values) == len(set(values)), "invalid or duplicate " + key)
    require(all(v in brew["casks"] for v in ("visual-studio-code", "setapp")), "current app reconciliation requires VS Code and Setapp casks")
    require(isinstance(brew["masApps"], dict) and all(clean(k) and type(v) is int and v > 0 for k, v in brew["masApps"].items()), "invalid Mac App Store inventory")
    Path(sys.argv[5]).write_text(json.dumps(data, ensure_ascii=False, indent=2, sort_keys=True) + "\n")
except (OSError, ValueError, TypeError, KeyError) as error:
    sys.exit("Personal configuration is invalid (" + type(error).__name__ + ")")
