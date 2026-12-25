"""Summarize explicit live reports for a single revision, region and backend."""
import argparse
import json
import re
from pathlib import Path

from conformance import Failed, SCENARIOS, registry, selected, unique


def summarize(reports):
    rows = registry()
    statuses = {shape: "unverified" for shape in rows}
    context = None
    echo = False
    for report in reports:
        current = {k: report[k] for k in ("commit", "dirty", "region", "backend")}
        # Historical reports can be viewed together, but have no verified echo or build.
        current["build_id"] = report.get("build_id")
        if current["build_id"] is not None and not re.fullmatch("[0-9a-f]{64}", current["build_id"]):
            raise Failed("invalid build ID")
        if context and context != current:
            raise Failed("reports must share a build, revision, dirty flag, region and backend")
        context = current
        scenario = report["scenario"]
        results = report["results"]
        if scenario not in SCENARIOS or set(results) != set(rows):
            raise Failed("report does not match the current registry")
        for shape, status in results.items():
            if status.startswith("skip: "):
                continue
            if shape != "com.amazonaws.sts#GetCallerIdentity" and not selected(rows[shape][0], scenario):
                raise Failed("result outside the selected scenario")
            if status == "pass":
                if statuses[shape] != "fail":
                    statuses[shape] = "pass"
                if (shape == "com.amazonaws.lambda#Invoke" and current["build_id"]
                        and report.get("echo_verified") is True):
                    echo = True
            elif status == "fail" or status.startswith("fail: "):
                # Never let a successful retry silently bury a failed run.
                statuses[shape] = "fail"
            else:
                raise Failed("unknown operation status")
    counts = {s: list(statuses.values()).count(s) for s in ("pass", "fail", "unverified")}
    return dict(**context, counts=counts, echo_passed=echo, results=statuses)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reports", type=Path, nargs="+")
    args = parser.parse_args()
    try:
        summary = summarize(json.loads(p.read_text(), object_pairs_hook=unique) for p in args.reports)
    except (OSError, KeyError, TypeError, ValueError, AttributeError, Failed) as exc:
        parser.error(str(exc) if isinstance(exc, Failed) else "invalid report")
    print(json.dumps(summary, indent=2))
    raise SystemExit(int(summary["counts"]["fail"] > 0))
