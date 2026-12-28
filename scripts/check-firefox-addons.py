"""Verify declared add-on downloads against the locked Firefox ESR."""
import hashlib
import json
from pathlib import Path
import plistlib
import re
import subprocess
import sys
import tempfile
import zipfile


DUTCH_ID = "nl-NL@dictionaries.addons.mozilla.org"
LANGPACK_ID = "langpack-nl@firefox.mozilla.org"
AMO_URL = r"https://addons\.mozilla\.org/firefox/downloads/latest/([a-z0-9-]+)/latest\.xpi"
CURL = [
    "curl", "--fail", "--silent", "--show-error", "--location",
    "--proto", "=https", "--proto-redir", "=https",
    "--connect-timeout", "10", "--max-time", "90", "--retry", "2",
    "--retry-delay", "2", "--max-filesize", str(64 * 1024 * 1024),
]


def require(condition, message):
    if not condition:
        raise ValueError(message)


def version_parts(version):
    require(re.fullmatch(r"[0-9]+(?:\.[0-9]+)*", version),
            "unsupported compatibility version")
    parts = tuple(map(int, version.split(".")))
    return parts + (0,) * max(0, 4 - len(parts))


def compatible(browser, minimum, maximum):
    current = version_parts(browser)
    if minimum and minimum != "*" and current < version_parts(minimum):
        return False
    if maximum and maximum != "*":
        if maximum.endswith(".*"):
            prefix = tuple(map(int, maximum[:-2].split(".")))
            return current[:len(prefix)] <= prefix
        return current <= version_parts(maximum)
    return True


def verified_manifest(archive, browser, addon_id):
    manifest = json.loads(archive.read("manifest.json"))
    gecko = manifest.get("browser_specific_settings", manifest.get("applications", {}))["gecko"]
    require(gecko["id"] == addon_id, "unexpected manifest add-on ID")
    require(compatible(browser, gecko.get("strict_min_version"), gecko.get("strict_max_version")),
            "manifest excludes locked Firefox")
    require(any(entry.filename.startswith("META-INF/") and entry.filename.endswith(".rsa")
                and entry.file_size > 0 for entry in archive.infolist()),
            "missing AMO signing metadata")
    return manifest


def validate(browser, addon_id, slug, metadata, xpi):
    current = metadata["current_version"]
    kind = "dictionary" if addon_id == DUTCH_ID else "extension"
    require(metadata["guid"] == addon_id and metadata["slug"] == slug,
            "unexpected AMO add-on identity")
    require(metadata["type"] == kind, "unexpected AMO add-on type")
    digest = hashlib.sha256(xpi.read_bytes()).hexdigest()
    require(current["file"]["hash"] == "sha256:" + digest,
            "download does not match the AMO release hash")
    bounds = current["compatibility"]["firefox"]
    require(compatible(browser, bounds.get("min"), bounds.get("max")),
            "AMO release is incompatible with locked Firefox")
    with zipfile.ZipFile(xpi) as archive:
        manifest = verified_manifest(archive, browser, addon_id)
        require(manifest["version"] == current["version"], "unexpected manifest release")
        if kind == "dictionary":
            dic = manifest["dictionaries"]["nl"]
            require(dic.endswith(".dic"), "unexpected Dutch dictionary file")
            for name in (dic, dic[:-4] + ".aff"):
                require(archive.getinfo(name).file_size > 0, "missing or empty Dutch dictionary file")
    return current["version"]


def download(url, path):
    subprocess.run([*CURL, "-o", str(path), url], check=True)


def validate_language_pack(browser, checksums, xpi):
    relative = "linux-x86_64/xpi/nl.xpi"
    hashes = [line.split()[0] for line in checksums.splitlines()
              if line.split()[-1:] == [relative]]
    require(len(hashes) == 1 and re.fullmatch(r"[a-f0-9]{128}", hashes[0]),
            "missing or ambiguous Mozilla release checksum")
    require(hashlib.sha512(xpi.read_bytes()).hexdigest() == hashes[0],
            "language pack does not match Mozilla release hash")
    with zipfile.ZipFile(xpi) as archive:
        manifest = verified_manifest(archive, browser, LANGPACK_ID)
        require(manifest["langpack_id"] == "nl" and "nl" in manifest["languages"],
                "unexpected language pack locale")
        return manifest["version"]


def check(esr_version, plist):
    browser = esr_version.removesuffix("esr")
    settings = plistlib.loads(Path(plist).read_bytes())["ExtensionSettings"]
    require(DUTCH_ID in settings and LANGPACK_ID in settings,
            "Dutch dictionary or language pack is not declared")
    with tempfile.TemporaryDirectory(prefix="firefox-addons-") as directory:
        metadata_file = Path(directory) / "amo.json"
        xpi = Path(directory) / "addon.xpi"
        for addon_id, policy in sorted(settings.items()):
            if addon_id == LANGPACK_ID:
                release = f"https://releases.mozilla.org/pub/firefox/releases/{esr_version}"
                url = f"{release}/linux-x86_64/xpi/nl.xpi"
                require(policy["install_url"] == url, "unexpected Mozilla language pack URL")
                download(f"{release}/SHA512SUMS", metadata_file)
                download(url, xpi)
                version = validate_language_pack(browser, metadata_file.read_text(), xpi)
                print(f"Dutch language pack {version} OK for Firefox {esr_version}", flush=True)
                continue
            url = policy["install_url"]
            match = re.fullmatch(AMO_URL, url)
            require(match is not None, f"{addon_id}: expected official AMO URL")
            require(policy["installation_mode"] in ("normal_installed", "force_installed"),
                    f"{addon_id}: unexpected installation mode")
            slug = match[1]
            try:
                # A release may change between the metadata and XPI requests.
                # Refresh both once, then fail closed if they still disagree.
                for attempt in range(2):
                    download(f"https://addons.mozilla.org/api/v5/addons/addon/{slug}/", metadata_file)
                    download(url, xpi)
                    metadata = json.loads(metadata_file.read_text())
                    digest = hashlib.sha256(xpi.read_bytes()).hexdigest()
                    if metadata["current_version"]["file"]["hash"] == "sha256:" + digest:
                        break
                version = validate(browser, addon_id, slug, metadata, xpi)
            except (OSError, ValueError, KeyError, TypeError, zipfile.BadZipFile,
                    subprocess.CalledProcessError) as error:
                raise ValueError(f"{slug}: {error}") from None
            print(f"{slug} {version} OK for Firefox {esr_version}", flush=True)


if __name__ == "__main__":
    try:
        check(*sys.argv[1:])
    except (OSError, ValueError, KeyError, TypeError, plistlib.InvalidFileException,
            zipfile.BadZipFile, subprocess.CalledProcessError) as error:
        sys.exit(f"Firefox add-on validation failed: {error}")
