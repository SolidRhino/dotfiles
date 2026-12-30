#!/usr/bin/env python3
"""Exercise the actual candidate preparation shell with disposable fixtures."""
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = ROOT / ".github/workflows/update-flake-lock.yml"
MARKER = "synthetic-lock-" + "credential-marker"


def prepare_script():
    # Keep the test tied to the actual updater, not a second implementation.
    text = WORKFLOW.read_text()
    block = text.split("        id: bump\n", 1)[1]
    command = re.search(r"^        run: \|\n((?:^          .*\n|^\n)+)", block, re.M)
    if command is None:
        raise AssertionError("Candidate preparation shell not found")
    return "\n".join(line[10:] for line in command.group(1).splitlines()) + "\n"


class CandidatePrivacy(unittest.TestCase):
    def run_candidate(self, *, changed, sensitive=False):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            repo = root / "repo"
            run = root / "run"
            manager = root / "manager/bin"
            scanner = root / "scanner/bin"
            bin_dir = root / "bin"
            for directory in (repo, run, manager, scanner, bin_dir):
                directory.mkdir(parents=True)
            env = dict(os.environ, GIT_CONFIG_GLOBAL="/dev/null",
                       GIT_CONFIG_NOSYSTEM="1", GIT_TERMINAL_PROMPT="0",
                       GITHUB_OUTPUT=str(root / "output"),
                       RUNNER_TEMP=str(run), UPDATE_GROUP="foundation",
                       GITHUB_RUN_ATTEMPT="1", FIXTURE=str(root),
                       PATH=str(bin_dir) + os.pathsep + os.environ["PATH"])
            def git(*args):
                subprocess.run(["git", *args], cwd=repo, env=env, check=True,
                               stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
            git("init", "-q")
            git("config", "user.name", "Fixture")
            git("config", "user.email", "fixture@example.invalid")
            git("config", "commit.gpgsign", "false")
            git("config", "core.hooksPath", "/dev/null")
            base = {"nodes": {"input": {"locked": {"rev": "a" * 40}}}}
            (repo / "flake.lock").write_text(json.dumps(base))
            git("add", "flake.lock")
            git("commit", "-qm", "base")
            candidate = {"nodes": {"input": {"locked": {"rev": ("b" if changed else "a") * 40}}}}
            if sensitive:
                candidate["nodes"]["input"]["locked"]["private_marker"] = MARKER
            (root / "candidate").write_text(json.dumps(candidate))
            def executable(path, body):
                path.write_text("#!/usr/bin/env bash\nset -euo pipefail\n" + body)
                path.chmod(0o700)
            executable(manager / "dotfiles", """
if [[ "$2" == inputs ]]; then
    echo input
elif grep -Fq 'synthetic-lock-credential-marker' flake.lock; then
    # Candidate validation diagnostics can also contain rejected data.
    echo synthetic-lock-credential-marker >&2
fi
""")
            executable(scanner / "privacy-scan", """
test "$1" = staged
git diff --cached --name-only | grep -Fxq flake.lock
git write-tree > "$FIXTURE/scanned-tree"
git show :flake.lock | grep -Fq 'synthetic-lock-credential-marker' || exit 0
# Intentionally emit the fabricated marker: workflow must suppress scanner output.
echo synthetic-lock-credential-marker >&2
exit 1
""")
            executable(bin_dir / "nix", """
if [[ "$1" == build ]]; then
    # A trusted scanner must be selected before any candidate lock replaces the base.
    git diff --quiet && git diff --cached --quiet
    case "${*: -1}" in
        .#dotfiles) printf '%s\\n' "$FIXTURE/manager" ;;
        .#privacy-scan) printf '%s\\n' "$FIXTURE/scanner" ;;
        *) exit 2 ;;
    esac
elif [[ "$1 $2" == "flake update" ]]; then
    cp "$FIXTURE/candidate" flake.lock
    if grep -Fq 'synthetic-lock-credential-marker' flake.lock; then
        # Nix can print changed input URLs before any candidate scan.
        echo synthetic-lock-credential-marker
        echo synthetic-lock-credential-marker >&2
    fi
else
    exit 2
fi
""")
            result = subprocess.run(["bash", "-c", prepare_script()], cwd=repo, env=env,
                                    capture_output=True, text=True)
            output_file = root / "output"
            output = output_file.read_text() if output_file.exists() else ""
            scanned = root / "scanned-tree"
            scanned_tree = scanned.read_text().strip() if scanned.exists() else None
            return result, output, scanned_tree

    def test_changed_candidate_scans_exact_staged_tree(self):
        result, output, scanned = self.run_candidate(changed=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("changed=true", output)
        self.assertIsNotNone(scanned)
        self.assertIn(f"tree={scanned}", output)

    def test_sensitive_candidate_never_becomes_publishable(self):
        result, output, scanned = self.run_candidate(changed=True, sensitive=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIsNotNone(scanned)
        self.assertNotIn("changed=true", output)
        self.assertNotIn("artifact=", output)
        self.assertNotIn(MARKER, result.stdout + result.stderr + output)

    def test_unchanged_candidate_is_noop(self):
        result, output, scanned = self.run_candidate(changed=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("changed=false", output)
        self.assertIsNone(scanned)


if __name__ == "__main__":
    unittest.main()
