"""Offline fixtures for GitHub's automatic macOS runner retry policy."""

from copy import deepcopy
from datetime import datetime, timedelta, timezone
import importlib.util
import json
import os
import re
import tempfile
from textwrap import dedent
from pathlib import Path
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location(
    "retry_macos", ROOT / ".github/scripts/retry-macos.py"
)
retry_macos = importlib.util.module_from_spec(spec)
spec.loader.exec_module(retry_macos)

NOW = datetime(2026, 12, 29, 9, 6, tzinfo=timezone.utc)
REPO = "SolidRhino/dotfiles"
MAIN = "a" * 40
MISSING_MAC = "Missing successful validation on aarch64-darwin (attestation not found)"
CAPACITY = "The job was not acquired by Runner of type hosted even after multiple attempts"


def stamp(time):
    return time.strftime("%Y-%m-%dT%H:%M:%SZ")


def run(run_id=13, group="apps", age=61):
    return {
        "id": run_id,
        "run_number": run_id,
        "run_attempt": 1,
        "head_branch": "main",
        "head_sha": MAIN,
        "head_repository": {"full_name": REPO},
        "path": ".github/workflows/update-flake-lock.yml",
        "event": "workflow_dispatch",
        "display_title": f"update-flake-lock: {group}",
        "status": "completed",
        "conclusion": "failure",
        "updated_at": stamp(NOW - timedelta(minutes=age)),
        "created_at": stamp(NOW - timedelta(minutes=age + 30)),
    }


def report(group, run_id, author=retry_macos.BOT, age=61):
    return {
        "user": {"login": author},
        "created_at": stamp(NOW - timedelta(minutes=age)),
        "body": (
            f"The {group} bump in https://github.com/{REPO}/actions/runs/"
            f"{run_id} did not publish; main remains on its previous validated inputs."
        ),
    }


def issue(group="apps", run_id=13, number=4):
    return {
        **report(group, run_id),
        "number": number,
        "state": "open",
        "labels": [{"name": "flake-lock"}, {"name": f"flake-lock-{group}"}],
    }


def step(name, conclusion="success"):
    return {"name": name, "status": "completed", "conclusion": conclusion}


def jobs():
    return [
        {
            "id": 100 + index,
            "check_run_url": f"https://api.github.com/repos/{REPO}/check-runs/{777 if name == retry_macos.DARWIN else 800 + index}",
            "name": name,
            "status": "completed",
            "conclusion": conclusion,
            "runner_id": 0 if name == retry_macos.DARWIN else 10,
            "steps": [step("Verify the exact candidate tree"), step("Ensure the validated inputs did not change"), step("Attest the validated tree")] if "linux" in name else [],
        }
        for index, (name, conclusion) in enumerate(retry_macos.EXPECTED_JOBS.items())
    ]


def publisher(items):
    return next(job for job in items if job["name"] == "publish")


def false_green(fake):
    job = publisher(fake.jobs)
    job.update(conclusion="failure", steps=[
        step("Download candidate lockfile"),
        step("Download successful native-build attestations"),
        step("Verify exact native-build attestations", "failure"),
        step("Publish only the validated tree", "skipped"),
    ])
    fake.publish_annotations = [MISSING_MAC]
    return job


def darwin(items):
    return next(job for job in items if job["name"] == retry_macos.DARWIN)


class API:
    def __init__(self):
        self.issues = [issue()]
        self.runs = [run()]
        self.comments = {}
        self.jobs = jobs()
        self.annotations = [CAPACITY]
        self.publish_annotations = []
        self.main = MAIN
        self.fresh_main = None
        self.main_reads = 0
        self.reads = 0
        self.fresh_runs = None
        self.total_count = None
        self.fresh_issue = None
        self.dispatched = []

    def query(self, path, *, paginated=False):
        root = f"repos/{REPO}/"
        if path == root + "git/ref/heads/main":
            self.main_reads += 1
            return {"object": {"sha": self.fresh_main if self.main_reads > 1 and self.fresh_main else self.main}}
        if path == root + "issues?state=open&labels=flake-lock&per_page=100":
            return [self.issues]
        if path.startswith(root + "issues/"):
            number = int(path.removeprefix(root + "issues/").split("/")[0])
            if path.endswith("/comments?per_page=100"):
                return [self.comments.get(number, [])]
            return self.fresh_issue or next(i for i in self.issues if i["number"] == number)
        if path == root + "actions/workflows/update-flake-lock.yml/runs?per_page=100":
            self.reads += 1
            runs = self.fresh_runs if self.fresh_runs is not None and self.reads > 1 else self.runs
            return {"total_count": self.total_count or len(runs), "workflow_runs": list(runs)}
        if path.startswith(root + "actions/runs/") and path.endswith("/jobs?per_page=100"):
            return [{"jobs": self.jobs}]
        if path == root + "check-runs/777/annotations?per_page=100":
            return [[{"message": text} for text in self.annotations]]
        if path == root + "check-runs/804/annotations?per_page=100":
            return [[{"message": text} for text in self.publish_annotations]]
        raise AssertionError(f"Unexpected API path: {path}")

    def execute(self):
        return retry_macos.retry(REPO, NOW, self.dispatched.append, self.query)


class RetryPolicy(unittest.TestCase):
    def test_schedule_mapping_matches_workflow(self):
        self.assertEqual(retry_macos.GROUPS, ("foundation", "firefox", "apps"))
        self.assertEqual(retry_macos.SCHEDULES, {
            "17 0,12 * * *": "foundation",
            "17 3,15 * * *": "firefox",
            "17 6,18 * * *": "apps",
        })
        updater = (ROOT / ".github/workflows/update-flake-lock.yml").read_text()
        self.assertEqual(re.findall(r'^    - cron: "([^"]+)"', updater, flags=re.MULTILINE),
                         list(retry_macos.SCHEDULES))
        options = updater.split("        options:\n", 1)[1].split("\n\n", 1)[0]
        self.assertEqual(re.findall(r"^          - (\w+)$", options, flags=re.MULTILINE),
                         [*retry_macos.GROUPS, "all"])
        for cron, group in retry_macos.SCHEDULES.items():
            self.assertIn(f'- cron: "{cron}"', updater)
            self.assertIn(f"github.event.schedule == '{cron}' && '{group}'", updater)
            candidate = run(group=cron)
            self.assertEqual(retry_macos.run_group(candidate), group)

    def test_retired_run_history_maps_to_apps_but_not_legacy_issues(self):
        for old_run in ("brew", "omp", "claude", "17 6 * * *", "17 12 * * *", "17 18 * * *"):
            with self.subTest(old_run=old_run):
                self.assertEqual(retry_macos.run_group(run(group=old_run)), "apps")
        self.assertEqual(retry_macos.run_group(run(group="17 0 * * *")), "foundation")
        self.assertEqual(retry_macos.run_group(run(group="17 3 * * *")), "firefox")
        for retired in ("brew", "omp", "claude"):
            fake = API()
            fake.issues = [issue(retired)]
            fake.runs = [run(group=retired)]
            self.assertIsNone(fake.execute())
            self.assertEqual(fake.dispatched, [])
            # A mixed current/retired label is ambiguous, not a valid new report.
            fake = API()
            fake.issues[0]["labels"].append({"name": f"flake-lock-{retired}"})
            self.assertIsNone(fake.execute())

    def test_apps_report_never_dispatches_from_a_retired_or_unnamed_candidate(self):
        for old_title in ("brew", "omp", "claude", "17 12 * * *", "17 6 * * *", "17 18 * * *"):
            fake = API()
            fake.runs = [run(group=old_title)]
            self.assertIsNone(fake.execute())
        fake = API()
        fake.runs[0]["display_title"] = "update-flake-lock"
        self.assertIsNone(fake.execute())

    def test_retired_dispatches_count_against_apps_cap_and_supersession(self):
        fake = API()
        fake.runs.extend([run(12, "omp", age=120), run(11, "brew", age=180)])
        self.assertIsNone(fake.execute())
        fake = API()
        fake.runs.insert(0, {**run(14, "claude"), "conclusion": "success"})
        self.assertIsNone(fake.execute())

    def test_reporter_resolves_retired_apps_issues_only_after_success(self):
        workflow = (ROOT / ".github/workflows/update-flake-lock.yml").read_text()
        script = "open_issues() {\n" + dedent(workflow.split("          open_issues() {\n", 1)[1].split(
            "          }\n", 1)[0]) + "\n}\n"
        fixtures = [issue("apps", number=80), issue("brew", number=79),
                    issue("omp", number=81), issue("claude", number=82),
                    issue("foundation", number=83), issue("firefox", number=84),
                    issue("all", number=85)]
        legacy = issue("all", number=10)
        legacy["title"] = "flake.lock update did not publish"
        legacy["labels"] = [{"name": "flake-lock"}]
        fixtures.append(legacy)
        mixed = issue("brew", number=86)
        mixed["labels"].append({"name": "flake-lock-foundation"})
        fixtures.append(mixed)
        pr = issue("brew", number=87)
        pr["pull_request"] = {}
        fixtures.append(pr)
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "issues.json"
            path.write_text(json.dumps(fixtures))
            def selected(group, scope):
                env = {**os.environ, "UPDATE_GROUP": group, "GITHUB_REPOSITORY": REPO,
                       "FIXTURE": str(path), "SCOPE": scope}
                result = subprocess.run(["bash", "-c", 'set -euo pipefail\n'
                    'gh() { cat "$FIXTURE"; }\nlabel="flake-lock-$UPDATE_GROUP"\n' + script +
                    'open_issues "$SCOPE"'], env=env, capture_output=True, text=True, check=True)
                return [int(number) for number in result.stdout.splitlines()]
            self.assertEqual(selected("apps", "resolved"), [79, 80, 81, 82])
            self.assertEqual(selected("apps", "failed"), [80])
            self.assertEqual(selected("firefox", "resolved"), [84])
            self.assertEqual(selected("all", "resolved"), [10, 79, 80, 81, 82, 83, 84, 85, 86])
            self.assertEqual(selected("all", "failed"), [10, 85])

    def test_positive_capacity_and_current_main_dispatch(self):
        fake = API()
        self.assertEqual(fake.execute(), "apps")
        self.assertEqual(fake.dispatched, ["apps"])
        self.assertEqual(fake.reads, 2)

    def test_false_green_missing_exact_mac_attestation_can_retry(self):
        fake = API()
        false_green(fake)
        self.assertEqual(fake.execute(), "apps")
        self.assertEqual(fake.dispatched, ["apps"])

    def test_false_green_requires_exact_annotation_and_skipped_writer(self):
        for messages, changes in (
            ([], {}),
            (["Missing successful validation on aarch64-darwin (check job status/runner availability)"], {}),
            (["Wrong validation tree on aarch64-darwin"], {}),
            ([MISSING_MAC, "Canceled by owner"], {}),
            ([MISSING_MAC, "Unexpected failure"], {}),
            ([MISSING_MAC], {"steps": [step("Publish only the validated tree", "failure")]}),
            ([MISSING_MAC], {"steps": [step("Verify exact native-build attestations", "failure")]}),
        ):
            with self.subTest(messages=messages, changes=changes):
                fake = API()
                false_green(fake).update(changes)
                fake.publish_annotations = messages
                self.assertIsNone(fake.execute())
                self.assertEqual(fake.dispatched, [])

    def test_other_publisher_step_failure_blocks_retry(self):
        fake = API()
        false_green(fake)["steps"].append(step("Post checkout", "failure"))
        self.assertIsNone(fake.execute())

    def test_both_linux_jobs_must_have_exact_tree_and_attestation_steps(self):
        for name in retry_macos.EXPECTED_JOBS:
            if "linux" not in name:
                continue
            for missing in ("Verify the exact candidate tree", "Ensure the validated inputs did not change", "Attest the validated tree"):
                with self.subTest(name=name, missing=missing):
                    fake = API()
                    false_green(fake)
                    job = next(job for job in fake.jobs if job["name"] == name)
                    job["steps"] = [s for s in job["steps"] if s["name"] != missing]
                    self.assertIsNone(fake.execute())

    def test_stale_head_and_head_race_fail_closed(self):
        for field in ("main", "fresh_main"):
            with self.subTest(field=field):
                fake = API()
                setattr(fake, field, "b" * 40)
                self.assertIsNone(fake.execute())
                self.assertEqual(fake.dispatched, [])
        fake = API()
        fake.runs[0]["head_repository"]["full_name"] = "fork/dotfiles"
        self.assertIsNone(fake.execute())

    def test_bounded_retry_history(self):
        fake = API()
        fake.runs.extend([run(12, age=120), run(11, age=180)])
        self.assertIsNone(fake.execute())
        self.assertEqual(fake.dispatched, [])

    def test_dispatch_cap_is_per_group_and_counts_creation_time(self):
        fake = API()
        fake.runs.extend([run(12, "firefox", age=120), run(11, age=1450)])
        self.assertEqual(fake.execute(), "apps")
        fake = API()
        old = run(11, age=120)
        old["created_at"] = stamp(NOW - timedelta(hours=25))
        fake.runs.extend([run(12, age=100), old])
        self.assertEqual(fake.execute(), "apps")

    def test_incomplete_dispatch_history_blocks_retry(self):
        fake = API()
        fake.total_count = 101
        with self.assertRaisesRegex(ValueError, "Incomplete retry history"):
            fake.execute()
        self.assertEqual(fake.dispatched, [])

    def test_manual_rerun_is_not_eligible_for_fresh_retry(self):
        fake = API()
        fake.runs[0]["run_attempt"] = 2
        self.assertIsNone(fake.execute())

    def test_attestation_gate_checks_linux_before_mac_and_distinguishes_mismatch(self):
        workflow = (ROOT / ".github/workflows/update-flake-lock.yml").read_text()
        block = workflow.split("      - name: Verify exact native-build attestations\n", 1)[1]
        script = dedent(block.split("        run: |\n", 1)[1].split(
            "      - name: Publish only the validated tree", 1)[0])
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            env = {**os.environ, "RUNNER_TEMP": folder, "GITHUB_RUN_ATTEMPT": "2", "TREE": MAIN}
            def write(system, value):
                path = root / "validation" / f"validated-2-{system}" / "tree"
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(value + "\n")

            def gate():
                return subprocess.run(["bash", "-c", script], env=env, capture_output=True, text=True)

            result = gate()
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Missing successful validation on x86_64-linux", result.stdout)
            self.assertNotIn(MISSING_MAC, result.stdout)
            write("x86_64-linux", MAIN)
            write("aarch64-linux", "b" * 40)
            result = gate()
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Wrong validation tree on aarch64-linux", result.stdout)
            write("aarch64-linux", MAIN)
            result = gate()
            self.assertEqual(result.returncode, 1)
            self.assertEqual(result.stdout.strip(), "::error::" + MISSING_MAC)
            write("aarch64-darwin", "b" * 40)
            result = gate()
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("Wrong validation tree on aarch64-darwin", result.stdout)
            self.assertNotIn(MISSING_MAC, result.stdout)
            write("aarch64-darwin", MAIN)
            self.assertEqual(gate().returncode, 0)

    def test_legacy_run_identified_by_bot_report(self):
        fake = API()
        fake.issues = [issue("firefox")]
        fake.runs = [run(group="firefox")]
        fake.runs[0]["display_title"] = "update-flake-lock"
        self.assertEqual(fake.execute(), "firefox")

    def test_fresh_group_only_when_issue_unresolved(self):
        fake = API()
        fake.issues[0]["state"] = "closed"
        self.assertIsNone(fake.execute())
        self.assertEqual(fake.dispatched, [])

    def test_untrusted_or_full_update_issue_is_ignored(self):
        fake = API()
        fake.issues[0]["user"]["login"] = "some-user"
        fake.issues.append(issue("all", run_id=5, number=9))
        self.assertIsNone(fake.execute())
        self.assertEqual(fake.dispatched, [])

    def test_latest_trusted_report_controls_group(self):
        fake = API()
        fake.comments[4] = [
            report("apps", 12, age=60),
            report("apps", 13, age=59),
            report("apps", 14, author="other-user", age=58),
        ]
        self.assertEqual(fake.execute(), "apps")
        self.assertEqual(fake.dispatched, ["apps"])

    def test_most_recent_bot_resolution_blocks_stale_report(self):
        fake = API()
        fake.comments[4] = [{**report("apps", 13, age=2), "body": "Resolved (apps): success"}]
        self.assertIsNone(fake.execute())

    def test_wait_at_least_one_hour(self):
        for age in (0, 59, 60):
            with self.subTest(age=age):
                fake = API()
                fake.runs[0] = run(age=age)
                self.assertEqual(fake.execute(), "apps" if age == 60 else None)

    def test_newer_runs_never_retry_same_group_or_ambiguous_group(self):
        for title in ("update-flake-lock: apps", "update-flake-lock: all", "update-flake-lock"):
            with self.subTest(title=title):
                fake = API()
                fake.runs.insert(0, {**run(14), "display_title": title, "conclusion": "success"})
                self.assertIsNone(fake.execute())
                self.assertEqual(fake.dispatched, [])

    def test_known_unrelated_run_does_not_block_completed_group(self):
        fake = API()
        fake.runs.insert(0, {**run(14, "firefox"), "conclusion": "success"})
        self.assertEqual(fake.execute(), "apps")

    def test_any_active_run_blocks_dispatch_including_test_branch(self):
        for status in ("queued", "in_progress", "pending", "requested", "waiting"):
            with self.subTest(status=status):
                fake = API()
                fake.runs.insert(0, {**run(14, "firefox"), "status": status, "head_branch": "test"})
                self.assertIsNone(fake.execute())

    def test_recheck_blocks_race_and_changed_attempt(self):
        for newer in ({**run(14, "firefox"), "status": "queued"}, {**run(), "run_attempt": 2}):
            with self.subTest(newer=newer):
                fake = API()
                fake.fresh_runs = [newer, *fake.runs]
                self.assertIsNone(fake.execute())
                self.assertEqual(fake.dispatched, [])

    def test_closed_issue_detected_on_recheck(self):
        fake = API()
        fake.fresh_issue = {**issue(), "state": "closed"}
        self.assertIsNone(fake.execute())

    def test_capacity_message_with_terminal_period(self):
        fake = API()
        fake.annotations = [CAPACITY + "."]
        self.assertEqual(fake.execute(), "apps")

    def test_runner_and_positive_annotation_required(self):
        for messages, changes in (
            ([], {}),
            (["Job timed out"], {}),
            ([CAPACITY, "Canceled by owner"], {}),
            ([CAPACITY, "The operation was canceled."], {}),
            ([CAPACITY, "Unknown runner failure"], {}),
            ([CAPACITY + ". The operation was canceled."], {}),
            ([CAPACITY + ". Unknown runner failure."], {}),
            ([CAPACITY], {"steps": [{"name": "Set up job"}]}),
            ([CAPACITY], {"runner_id": 44}),
            ([CAPACITY], {"conclusion": "failure"}),
        ):
            with self.subTest(messages=messages, changes=changes):
                fake = API()
                fake.annotations = messages
                darwin(fake.jobs).update(changes)
                self.assertIsNone(fake.execute())

    def test_no_retry_on_other_job_failure_or_unknown_completion(self):
        for name in retry_macos.EXPECTED_JOBS:
            if name == retry_macos.DARWIN:
                continue
            with self.subTest(name=name):
                fake = API()
                next(job for job in fake.jobs if job["name"] == name)["conclusion"] = "failure"
                self.assertIsNone(fake.execute())
        fake = API()
        fake.jobs.pop()
        self.assertIsNone(fake.execute())
        fake = API()
        fake.runs[0]["conclusion"] = "cancelled"
        self.assertIsNone(fake.execute())

    def test_duplicate_group_issues_not_used(self):
        fake = API()
        fake.issues.append(issue(number=99))
        self.assertIsNone(fake.execute())

    def test_one_oldest_group_at_a_time(self):
        fake = API()
        fake.runs.append(run(12, "firefox", age=120))
        fake.issues.append(issue("firefox", run_id=12, number=33))
        self.assertEqual(fake.execute(), "firefox")
        self.assertEqual(fake.dispatched, ["firefox"])

    def test_annotation_api_failure_never_dispatches(self):
        fake = API()
        query = fake.query

        def failing(path, *, paginated=False):
            if "/annotations?" in path:
                raise subprocess.CalledProcessError(1, ["gh", "api", path])
            return query(path, paginated=paginated)

        with self.assertRaises(subprocess.CalledProcessError):
            retry_macos.retry(REPO, NOW, fake.dispatched.append, failing)
        self.assertEqual(fake.dispatched, [])


if __name__ == "__main__":
    unittest.main()
