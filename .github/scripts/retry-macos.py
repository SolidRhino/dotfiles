"""Retry a lockfile group only when GitHub confirms hosted macOS capacity failure."""

from datetime import datetime, timedelta, timezone
import json
import re
import subprocess

GROUPS = ("foundation", "firefox", "apps")
SCHEDULES = dict(zip(
    ("17 0,12 * * *", "17 3,15 * * *", "17 6,18 * * *"),
    GROUPS,
))
RETIRED_GROUPS = ("brew", "omp", "claude")
# Older runs remain relevant when deciding whether a new retry is safe, but
# retired-group reports never authorize dispatch of the broader apps group.
HISTORICAL_GROUPS = {
    "17 0 * * *": "foundation",
    "17 3 * * *": "firefox",
    "17 6 * * *": "apps",
    "17 12 * * *": "apps",
    "17 18 * * *": "apps",
    **dict.fromkeys(RETIRED_GROUPS, "apps"),
}
WORKFLOW = "update-flake-lock.yml"
BOT = "github-actions[bot]"
# Accept only the known acquisition annotation, not a substring that could
# also include cancellation or another failure in the same message.
CAPACITY = re.compile(r"The job was not acquired by Runner of type hosted even after multiple attempts\.?")
SHA = re.compile(r"[0-9a-f]{40}")
WAIT = timedelta(hours=1)
RETRY_WINDOW = timedelta(hours=24)
MAX_DISPATCHES = 3
MISSING_MAC = "Missing successful validation on aarch64-darwin (attestation not found)"
EXPECTED_JOBS = {
    "prepare": "success",
    "validate / check x86_64-linux": "success",
    "validate / check aarch64-linux": "success",
    "validate / check aarch64-darwin": "cancelled",
    "publish": "skipped",
    "report": "success",
}
DARWIN = "validate / check aarch64-darwin"


def api(path, *, paginated=False):
    command = ["gh", "api", path]
    if paginated:
        command += ["--paginate", "--slurp"]
    return json.loads(subprocess.check_output(command, text=True))


def timestamp(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def run_group(run, *, historical=True):
    """Unambiguously identify new runs, including scheduled runs and full updates."""
    title = run.get("display_title", "")
    if not title.startswith("update-flake-lock: "):
        return None
    title = title.removeprefix("update-flake-lock: ")
    current = SCHEDULES.get(title, title if title in (*GROUPS, "all") else None)
    return current or (HISTORICAL_GROUPS.get(title) if historical else None)


def issue_group(issue):
    if (issue.get("state") != "open" or "pull_request" in issue
            or issue.get("user", {}).get("login") != BOT):
        return None
    labels = {label["name"] for label in issue["labels"]}
    groups = [group for group in GROUPS if f"flake-lock-{group}" in labels]
    if ("flake-lock" in labels and len(groups) == 1 and "flake-lock-all" not in labels
            and not any(f"flake-lock-{retired}" in labels for retired in RETIRED_GROUPS)):
        return groups[0]
    return None


def reported_run(repo, group, issue, comments):
    """Trust only the workflow's last bot-authored report, not issue text from users."""
    records = [issue, *comments]
    _, last = max(
        ((index, record) for index, record in enumerate(records)
         if record["user"]["login"] == BOT),
        key=lambda entry: (timestamp(entry[1]["created_at"]), entry[0]),
    )
    prefix = f"The {group} bump in https://github.com/{repo}/actions/runs/"
    match = re.match(re.escape(prefix) + r"([0-9]+) did not publish;", last["body"] or "")
    return int(match.group(1)) if match else None


def eligible_run(runs, run_id, group, now, repo, main):
    """Fail closed for active, newer ambiguous, or recently completed runs."""
    if any(run["status"] != "completed" for run in runs):
        return None
    run = next((run for run in runs if run["id"] == run_id), None)
    if (not run or run.get("head_branch") != "main"
            or (run.get("head_repository") or {}).get("full_name") != repo
            or run.get("head_sha") != main
            or type(run.get("run_attempt")) is not int or run["run_attempt"] != 1
            or run.get("path") != f".github/workflows/{WORKFLOW}"
            or run.get("event") not in ("schedule", "workflow_dispatch")
            or run.get("conclusion") != "failure"
            or (run_group(run, historical=False) != group
                and not (group != "apps" and run.get("display_title") == "update-flake-lock"))
            or not WAIT <= now - timestamp(run["updated_at"]) <= RETRY_WINDOW):
        return None
    # Older workflows lacked a run-name. Their trusted report identifies the
    # failed group, but a newer unnamed main run might supersede that report.
    for later in runs:
        if later["run_number"] <= run["run_number"] or later["head_branch"] != "main":
            continue
        if run_group(later) in (None, group, "all"):
            return None
    # Fresh dispatches create new run IDs, not additional run_attempts.
    # Count manual dispatches too, since their source cannot be distinguished.
    dispatches = sum(
        1 for other in runs
        if other["head_branch"] == "main" and other["event"] == "workflow_dispatch"
        and now - timestamp(other["created_at"]) <= RETRY_WINDOW
        and run_group(other) in (None, group, "all")
    )
    if dispatches >= MAX_DISPATCHES:
        return None
    return run


def step_concluded(job, name, conclusion):
    matches = [step for step in job.get("steps") or [] if step.get("name") == name]
    return (len(matches) == 1 and matches[0].get("status") == "completed"
            and matches[0].get("conclusion") == conclusion)


def check_messages(job, annotations):
    check_id = str(job.get("check_run_url") or "").rsplit("/", 1)[-1]
    if not check_id.isdecimal():
        return None
    return annotations(check_id)


def publisher_blocked_on_mac(job, annotations):
    # A separate gate checks both Linux trees before the exact missing-Mac
    # marker. The commit/push step must explicitly have been skipped.
    if not (job.get("conclusion") == "failure"
            and step_concluded(job, "Download candidate lockfile", "success")
            and step_concluded(job, "Download successful native-build attestations", "success")
            and step_concluded(job, "Verify exact native-build attestations", "failure")
            and step_concluded(job, "Publish only the validated tree", "skipped")
            and all(step.get("status") == "completed" and
                    (step.get("name") == "Verify exact native-build attestations"
                     or step.get("conclusion") in ("success", "skipped"))
                    for step in job.get("steps") or [])):
        return False
    messages = check_messages(job, annotations)
    # GitHub may also annotate the failed shell step with its generic exit code.
    return (messages is not None and messages.count(MISSING_MAC) == 1
            and all(message in (MISSING_MAC, "Process completed with exit code 1.")
                    for message in messages))


def capacity_failure(jobs, annotations):
    """Require every other expected job to finish and positive acquisition evidence."""
    if len(jobs) != len(EXPECTED_JOBS):
        return False
    actual = {job["name"]: job["conclusion"] for job in jobs}
    if (actual not in (EXPECTED_JOBS, {**EXPECTED_JOBS, "publish": "failure"})
            or any(job["status"] != "completed" for job in jobs)):
        return False
    for job in jobs:
        if "linux" in job["name"] and not all(
            step_concluded(job, step, "success") for step in (
                "Verify the exact candidate tree",
                "Ensure the validated inputs did not change",
                "Attest the validated tree",
            )
        ):
            return False
    publisher = next(job for job in jobs if job["name"] == "publish")
    if publisher["conclusion"] == "skipped":
        if publisher.get("steps") not in ([], None):
            return False
    elif not publisher_blocked_on_mac(publisher, annotations):
        return False
    darwin = next(job for job in jobs if job["name"] == DARWIN)
    if darwin.get("runner_id") != 0 or darwin.get("steps") not in ([], None):
        return False
    messages = check_messages(darwin, annotations)
    return bool(messages) and all(
        CAPACITY.fullmatch(message) for message in messages
    )


def retry(repo, now, dispatch, query=api):
    def pages(path):
        return query(path, paginated=True)

    def comments(issue):
        return [comment for page in pages(
            f"repos/{repo}/issues/{issue['number']}/comments?per_page=100"
        ) for comment in page]

    def runs():
        data = query(f"repos/{repo}/actions/workflows/{WORKFLOW}/runs?per_page=100")
        recent = data["workflow_runs"]
        # A truncated window must not hide a prior dispatch from the cap.
        if data["total_count"] > len(recent) and (
            not recent or any(
                "created_at" not in run for run in recent
            ) or now - min(timestamp(run["created_at"]) for run in recent) <= RETRY_WINDOW
        ):
            raise ValueError("Incomplete retry history")
        # The newest 100 runs are enough to identify a recent failure, but an
        # unusually old active run must not be displaced from the queue.
        if data["total_count"] > len(recent):
            for status in ("requested", "waiting", "pending", "queued", "in_progress"):
                active = query(
                    f"repos/{repo}/actions/workflows/{WORKFLOW}/runs"
                    f"?status={status}&per_page=1"
                )
                if active["total_count"]:
                    recent += active["workflow_runs"]
        return recent

    def annotations(check_id):
        return [entry["message"] for page in pages(
            f"repos/{repo}/check-runs/{check_id}/annotations?per_page=100"
        ) for entry in page]

    grouped = {group: [] for group in GROUPS}
    for page in pages(f"repos/{repo}/issues?state=open&labels=flake-lock&per_page=100"):
        for issue in page:
            group = issue_group(issue)
            if group:
                grouped[group].append(issue)
    if not any(grouped.values()):
        print("No open automatic group updates.")
        return None

    def current_main():
        sha = query(f"repos/{repo}/git/ref/heads/main")["object"]["sha"]
        if not SHA.fullmatch(sha):
            raise ValueError("Invalid main SHA")
        return sha

    main = current_main()
    recent = runs()
    candidates = []
    for group, issues in grouped.items():
        # Leave duplicate issues for the existing reporter to reconcile.
        if len(issues) != 1:
            continue
        issue = issues[0]
        run_id = reported_run(repo, group, issue, comments(issue))
        run = eligible_run(recent, run_id, group, now, repo, main)
        if not run:
            continue
        jobs = [job for page in pages(
            f"repos/{repo}/actions/runs/{run_id}/jobs?per_page=100"
        ) for job in page["jobs"]]
        if capacity_failure(jobs, annotations):
            candidates.append((timestamp(run["updated_at"]), group, issue, run))

    if not candidates:
        print("No eligible macOS capacity failures.")
        return None

    # Process one oldest eligible group, so every dispatch gets a fresh main
    # rather than queueing multiple candidates based on the same lockfile.
    _, group, issue, run = min(candidates, key=lambda candidate: candidate[:2])
    fresh_issue = query(f"repos/{repo}/issues/{issue['number']}")
    if (issue_group(fresh_issue) != group
            or reported_run(repo, group, fresh_issue, comments(fresh_issue)) != run["id"]):
        print("Issue changed; retry deferred.")
        return None
    latest = eligible_run(runs(), run["id"], group, now, repo, main)
    if (not latest or latest["run_attempt"] != run["run_attempt"]
            or latest["updated_at"] != run["updated_at"]):
        print("Update workflow changed; retry deferred.")
        return None

    if current_main() != main:
        print("Main changed; retry deferred.")
        return None

    dispatch(group)
    return group


if __name__ == "__main__":
    import os
    import sys

    repository = os.environ["GITHUB_REPOSITORY"]

    def dispatch(group):
        if os.environ.get("RETRY_DISPATCH") != "true":
            print(f"Would retry {group} from current main (dry run).")
            return
        subprocess.run(
            ["gh", "workflow", "run", WORKFLOW, "--repo", repository,
             "--ref", "main", "-f", f"group={group}"],
            check=True,
        )
        print(f"Dispatched a fresh {group} update from main.")

    # API errors, malformed responses, and unknown annotations fail closed.
    try:
        retry(repository, datetime.now(timezone.utc), dispatch)
    except (subprocess.CalledProcessError, ValueError, KeyError, TypeError) as error:
        print(f"Cannot safely select an automatic retry: {error}", file=sys.stderr)
        sys.exit(1)
