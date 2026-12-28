"""Validate the public Dutch dictionary download without installing it."""
import hashlib
import json
from pathlib import Path
import re
import sys
import zipfile


def require(condition, message):
    if not condition:
        raise ValueError(message)


def version_parts(version):
    require(re.fullmatch(r"[0-9]+(?:\.[0-9]+)*", version), "unsupported compatibility version")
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


def check(esr_version, metadata_path, xpi_path):
    browser = esr_version.removesuffix("esr")
    metadata = json.loads(Path(metadata_path).read_text())
    current = metadata["current_version"]
    require(metadata.get("type") == "dictionary", "AMO entry is not a dictionary")
    xpi = Path(xpi_path)
    digest = hashlib.sha256(xpi.read_bytes()).hexdigest()
    require(current["file"]["hash"] == "sha256:" + digest,
            "download does not match the current AMO release hash (retry if it just updated)")
    bounds = current["compatibility"]["firefox"]
    require(compatible(browser, bounds.get("min"), bounds.get("max")),
            "AMO dictionary is incompatible with the locked Firefox version")
    with zipfile.ZipFile(xpi) as archive:
        manifest = json.loads(archive.read("manifest.json"))
        gecko = manifest.get("browser_specific_settings", manifest.get("applications", {}))["gecko"]
        require(gecko["id"] == "nl-NL@dictionaries.addons.mozilla.org", "unexpected add-on ID")
        require(manifest["version"] == current["version"], "unexpected dictionary release")
        require(compatible(browser, gecko.get("strict_min_version"), gecko.get("strict_max_version")),
                "dictionary manifest excludes the locked Firefox version")
        dic = manifest["dictionaries"]["nl"]
        require(dic.endswith(".dic"), "unexpected Dutch dictionary file")
        for name in (dic, dic[:-4] + ".aff"):
            require(archive.getinfo(name).file_size > 0, "missing or empty Dutch dictionary file")
        require(any(name.startswith("META-INF/") and name.endswith(".rsa") for name in archive.namelist()),
                "missing AMO signing metadata")
    print(f"Dutch dictionary {manifest['version']} OK for Firefox {esr_version}")


if __name__ == "__main__":
    try:
        check(*sys.argv[1:])
    except (OSError, ValueError, KeyError, TypeError, zipfile.BadZipFile) as error:
        sys.exit(f"Dutch Firefox dictionary validation failed: {error}")
