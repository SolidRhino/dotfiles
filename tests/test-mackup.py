#!/usr/bin/env python3
"""Validate the preference policy and run Mackup only inside a synthetic HOME."""

import argparse
import configparser
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

REPO = Path(__file__).resolve().parents[1]
SAFE = {
    "dotfiles-keyboard-preferences": {
        "Library/KeyBindings/DefaultKeyBinding.dict",
        "Library/Preferences/com.apple.symbolichotkeys.plist",
    },
    "dotfiles-rectangle-preferences": {
        "Library/Preferences/com.knollsoft.Rectangle.plist",
    },
    "dotfiles-intellij-preferences": {
        f"Library/Application Support/JetBrains/IntelliJIdea{version}/options/{name}.xml"
        for version in ("2025.3", "2026.2")
        for name in ("editor", "colors.scheme", "keymap", "ui.lnf")
    },
}
UNSAFE = {
    ".codex/auth.json",
    ".context7/credentials.json",
    ".local/share/opencode/auth.json",
    ".aws/credentials",
    ".npmrc",
    ".pypirc",
    ".docker/config.json",
    ".ssh/id_example",
    ".config/op/plugins.sh",
    "Library/Application Support/JetBrains/IntelliJIdea2025.3/options/security.xml",
    "Library/Application Support/JetBrains/IntelliJIdea2026.2/plugins/example/credentials.json",
    "Library/Application Support/Code/User/globalStorage/example/credentials.json",
}


def parse(path, *, preserve_case=False):
    cfg = configparser.ConfigParser(allow_no_value=True, interpolation=None)
    if preserve_case:
        cfg.optionxform = str
    with path.open() as stream:
        cfg.read_file(stream)
    return cfg


def check_policy(config, definitions):
    cfg = parse(config)
    assert cfg.has_section("applications_to_sync"), "Unsafe default: Mackup has no explicit allowlist"
    assert set(cfg["applications_to_sync"]) == SAFE.keys()
    assert not cfg.has_section("applications_to_ignore"), "Do not fall back to a blacklist"
    assert cfg["storage"]["engine"] == "icloud"
    assert cfg["storage"]["directory"] == "Mackup-Preferences"
    assert cfg["mackup"]["mode"] == "copy"
    assert {p.stem for p in definitions.glob("*.cfg")} == SAFE.keys()
    for name, paths in SAFE.items():
        definition = parse(definitions / f"{name}.cfg", preserve_case=True)
        assert set(definition.sections()) == {"application", "configuration_files"}
        assert set(definition["configuration_files"]) == paths, name
    print("Explicit file-only preference allowlist verified")


def put(home, path, value):
    target = home / path
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text(value)


def copy_active_policy(config, definitions, home):
    # Copy file contents, not Nix store modes; the synthetic HOME must be
    # writable to exercise stale and malicious definition overrides safely.
    shutil.copyfile(config, home / ".mackup.cfg")
    destination = home / ".mackup"
    destination.mkdir(mode=0o700)
    for definition in definitions.glob("*.cfg"):
        shutil.copyfile(definition, destination / definition.name)


def check_fixture_copy():
    """Generated home-files come from an immutable, read-only Nix store."""
    with tempfile.TemporaryDirectory(prefix="dotfiles-mackup-copy-") as temp:
        generated = Path(temp) / "generated"
        definitions = generated / ".mackup"
        definition = definitions / "example.cfg"
        put(generated, ".mackup.cfg", "synthetic generated policy\n")
        put(definitions, "example.cfg", "synthetic generated definition\n")
        definition.chmod(0o400)
        definitions.chmod(0o500)
        (generated / ".mackup.cfg").chmod(0o400)
        home = Path(temp) / "home"
        home.mkdir()
        copy_active_policy(generated / ".mackup.cfg", definitions, home)
        # Both adding and modifying definitions are required by the native fixture.
        put(home, ".mackup/unlisted.cfg", "synthetic unlisted definition\n")
        put(home, ".mackup/example.cfg", "synthetic modified definition\n")
        assert (definitions.stat().st_mode & 0o777) == 0o500
        assert (definition.stat().st_mode & 0o777) == 0o400
        assert definition.read_text() == "synthetic generated definition\n"
        assert (home / ".mackup").stat().st_mode & 0o200
        assert (home / ".mackup/example.cfg").stat().st_mode & 0o200
        assert (generated / ".mackup.cfg").stat().st_mode & 0o777 == 0o400
        print("Immutable generated policy copied to writable synthetic HOME")


def check_native(config, definitions):
    with tempfile.TemporaryDirectory(prefix="dotfiles-mackup-") as temp:
        home = Path(temp) / "home"
        home.mkdir()
        cloud = home / "Library/Mobile Documents/com~apple~CloudDocs"
        cloud.mkdir(parents=True)
        copy_active_policy(config, definitions, home)
        # Unlisted custom apps must not silently expand the backup scope.
        put(home, ".mackup/unlisted.cfg", "[application]\nname = Unlisted\n[configuration_files]\n.codex/auth.json\n")
        safe_paths = set().union(*SAFE.values())
        for path in safe_paths:
            put(home, path, f"synthetic preference: {path}\n")
        for path in UNSAFE:
            put(home, path, "synthetic credential marker\n")
        env = {"HOME": str(home), "XDG_CONFIG_HOME": str(home / ".config"), "PATH": os.environ["PATH"]}
        # Neither the real user HOME nor the actual iCloud directory is used.
        command = ["just", "backup"]
        subprocess.run(command, cwd=REPO, env=env, check=True)
        exposed = sorted(str(path.relative_to(cloud)) for path in cloud.rglob("*")
                         if path.is_file() and "synthetic credential marker" in path.read_text())
        assert not exposed, f"Credential markers copied: {exposed}"
        backup = cloud / "Mackup-Preferences"
        actual = {str(path.relative_to(backup)) for path in backup.rglob("*") if path.is_file()}
        assert actual == safe_paths, f"Unexpected backup paths: {actual ^ safe_paths}"
        for path in safe_paths:
            assert (backup / path).read_bytes() == (home / path).read_bytes()
            assert not (home / path).is_symlink()
        for path in UNSAFE:
            assert (home / path).read_text() == "synthetic credential marker\n"
        # Refuse stale active settings BEFORE invoking Mackup.
        put(home, ".mackup.cfg", "[storage]\nengine = icloud\n[applications_to_ignore]\nssh\n")
        result = subprocess.run(command, cwd=REPO, env=env, capture_output=True, text=True)
        assert result.returncode != 0, "Stale active Mackup policy accepted"
        assert not (cloud / "Mackup").exists(), "Old backup directory was created"
        shutil.copyfile(config, home / ".mackup.cfg")
        put(home, ".mackup/dotfiles-keyboard-preferences.cfg",
            "[application]\nname = Unsafe override\n[configuration_files]\n.codex/auth.json\n")
        result = subprocess.run(command, cwd=REPO, env=env, capture_output=True, text=True)
        assert result.returncode != 0, "Modified active application definition accepted"
        shutil.copyfile(definitions / "dotfiles-keyboard-preferences.cfg",
                        home / ".mackup/dotfiles-keyboard-preferences.cfg")
        # Do not let a nominal preference file become a secret-bearing directory
        # or a symlink to a credential file.
        preference = home / "Library/KeyBindings/DefaultKeyBinding.dict"
        preference.unlink()
        preference.mkdir()
        put(preference, "private.json", "synthetic credential marker\n")
        result = subprocess.run(command, cwd=REPO, env=env, capture_output=True, text=True)
        assert result.returncode != 0 and "non-regular preference" in result.stderr
        shutil.rmtree(preference)
        preference.symlink_to(home / ".codex/auth.json")
        result = subprocess.run(command, cwd=REPO, env=env, capture_output=True, text=True)
        assert result.returncode != 0 and "non-regular preference" in result.stderr
        preference.unlink()
        put(home, str(preference.relative_to(home)), "synthetic preference restored\n")
        # The older destination is left intact even when a new backup succeeds.
        put(cloud, "Mackup/legacy-file", "synthetic legacy backup\n")
        subprocess.run(command, cwd=REPO, env=env, check=True)
        assert (cloud / "Mackup/legacy-file").read_text() == "synthetic legacy backup\n"
        assert {str(p.relative_to(cloud / "Mackup")) for p in (cloud / "Mackup").rglob("*") if p.is_file()} == {"legacy-file"}
        # Test all alias variants independently; only disposable files are involved.
        accepted = []
        def reject_alias(label, target, alias):
            moved = target.with_name(target.name + "-original")
            target.rename(moved)
            target.symlink_to(alias, target_is_directory=True)
            result = subprocess.run(command, cwd=REPO, env=env, capture_output=True, text=True)
            if result.returncode == 0:
                accepted.append(label)
            target.unlink()
            moved.rename(target)

        outside = Path(temp) / "outside"
        outside.mkdir()
        put(outside, "DefaultKeyBinding.dict", "synthetic credential marker\n")
        reject_alias("source ancestor", preference.parent, outside)
        legacy = cloud / "Mackup"
        reject_alias("destination root", backup, legacy)
        reject_alias("destination descendant", backup / "Library/KeyBindings", legacy)
        alternate_cloud = Path(temp) / "alternate-cloud"
        alternate_cloud.mkdir()
        reject_alias("iCloud ancestor", cloud, alternate_cloud)
        assert not accepted, f"Symlinked path components accepted: {accepted}"
        assert {str(p.relative_to(legacy)) for p in legacy.rglob("*") if p.is_file()} == {"legacy-file"}
        assert (legacy / "legacy-file").read_text() == "synthetic legacy backup\n"
        assert not (alternate_cloud / "Mackup-Preferences").exists()
        print("Native just backup: safe preferences copied; credentials, stale config, non-regular paths and symlinked ancestors excluded; legacy destination retained")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--generated-home", type=Path, help="Use generated Home Manager home-files instead of policy sources")
    parser.add_argument("--policy-only", action="store_true", help="Skip the native macOS exercise")
    args = parser.parse_args()
    if args.generated_home:
        config = args.generated_home / ".mackup.cfg"
        definitions = args.generated_home / ".mackup"
    else:
        config = REPO / "home/mackup/mackup.cfg"
        definitions = REPO / "home/mackup/apps"
    check_fixture_copy()
    check_policy(config, definitions)
    if sys.platform == "darwin" and not args.policy_only:
        check_native(config, definitions)


if __name__ == "__main__":
    main()
