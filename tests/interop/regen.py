#!/usr/bin/env python3
"""Regenerate or check the pinned AWS SDK for Go v2 reference fixtures."""

import argparse
import difflib
from pathlib import Path
import subprocess
import sys
import tempfile

INTEROP_DIR = Path(__file__).resolve().parent
FIXTURES_DIR = INTEROP_DIR / "fixtures"

EXPECTED_FILES = (
    "sigv4_vectors.json",
    "s3_protocol_vectors.json",
    "dynamodb_protocol_vectors.json",
    "ec2_protocol_vectors.json",
    "lambda_protocol_vectors.json",
    "sts_protocol_vectors.json",
    "secretsmanager_protocol_vectors.json",
    "kms_protocol_vectors.json",
    "ses_protocol_vectors.json",
    "ssm_protocol_vectors.json",
)


def build_and_run(out_dir: Path) -> None:
    with tempfile.TemporaryDirectory(prefix="aws-interop-") as tmp:
        tmp_path = Path(tmp)
        bin_path = tmp_path / "awsinterop"
        subprocess.run(
            ["go", "build", "-o", str(bin_path), "."],
            cwd=INTEROP_DIR,
            check=True,
        )
        subprocess.run(
            [str(bin_path), "-out-dir", str(out_dir)],
            cwd=INTEROP_DIR,
            check=True,
        )


def check_fixtures() -> int:
    with tempfile.TemporaryDirectory(prefix="aws-interop-check-") as tmp:
        fresh_dir = Path(tmp)
        build_and_run(fresh_dir)
        mismatches = 0
        for name in EXPECTED_FILES:
            committed = FIXTURES_DIR / name
            fresh = fresh_dir / name
            if not committed.exists():
                print(f"MISSING committed fixture: {committed}", file=sys.stderr)
                mismatches += 1
                continue
            c_text = committed.read_text(encoding="utf-8")
            f_text = fresh.read_text(encoding="utf-8")
            if c_text != f_text:
                print(f"DRIFT detected in {committed}:", file=sys.stderr)
                diff = difflib.unified_diff(
                    c_text.splitlines(keepends=True),
                    f_text.splitlines(keepends=True),
                    fromfile=f"committed/{name}",
                    tofile=f"fresh/{name}",
                    n=3,
                )
                sys.stderr.writelines(list(diff)[:80])
                mismatches += 1
        if mismatches:
            print(
                f"{mismatches} fixture file(s) differ; run `python3 tests/interop/regen.py`",
                file=sys.stderr,
            )
            return 1
        print("OK: all AWS Go SDK v2 interop fixtures match fresh offline generation byte-for-byte.")
        return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--check",
        action="store_true",
        help="regenerate into a temp dir and fail if committed fixtures differ",
    )
    args = parser.parse_args()
    if args.check:
        return check_fixtures()
    FIXTURES_DIR.mkdir(parents=True, exist_ok=True)
    build_and_run(FIXTURES_DIR)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
