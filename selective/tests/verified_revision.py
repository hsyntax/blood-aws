"""Decide whether a release tag can reuse a successful models.yml run."""
import json
import os
import re
import subprocess
import sys


def verified(run, sha):
    if run.get("head_sha") != sha or run.get("conclusion") != "success":
        return False
    if run.get("event") == "push":
        return run.get("head_branch") == "main"
    if run.get("event") != "pull_request":
        return False

    # Actions identifies a PR run by its head but checks out a test merge.
    # Only reuse it when the head already contained the entire tested base.
    for pr in run.get("pull_requests") or []:
        base = pr.get("base", {}).get("sha", "")
        if pr.get("head", {}).get("sha") == sha and re.fullmatch("[0-9a-f]{40}", base):
            if subprocess.run(["git", "merge-base", "--is-ancestor", base, sha]).returncode == 0:
                return True
    return False


if __name__ == "__main__":
    try:
        runs = json.load(sys.stdin)["workflow_runs"]
    except (ValueError, KeyError, TypeError):
        sys.exit("Verification history unavailable")
    for run in runs:
        if verified(run, os.environ["GITHUB_SHA"]):
            print("Reusing successful SDK verification run", run["id"])
            sys.exit(0)
    sys.exit(1)
