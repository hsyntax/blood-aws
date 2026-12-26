"""Read-only AWS smoke test. No resource creation, application writes or function invocations."""
import argparse
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--region", required=True)
    parser.add_argument("--profile", help="export temporary credentials using AWS CLI v2")
    parser.add_argument("--bucket", help="also list at most one key")
    parser.add_argument("--table", help="also perform one count-only Scan with Limit=1")
    parser.add_argument("--experimental-native", action="store_true",
                        help="use unaudited Blood TLS and cryptography with test credentials only")
    args = parser.parse_args()
    env = {"AWS_REGION": args.region, "SDK_LIVE_TEST": "1", "AWS_EC2_METADATA_DISABLED": "true"}
    if args.profile:
        result = subprocess.check_output(["aws", "configure", "export-credentials", "--profile",
                                          args.profile, "--format", "process"])
        keys = json.loads(result)
        env.update(AWS_ACCESS_KEY_ID=keys["AccessKeyId"], AWS_SECRET_ACCESS_KEY=keys["SecretAccessKey"],
                   AWS_SESSION_TOKEN=keys.get("SessionToken", ""))
    else:
        for key in ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"):
            env[key] = os.environ.get(key, "")
    if not env["AWS_SESSION_TOKEN"]:
        parser.error("use temporary credentials for this smoke test")
    if args.bucket:
        env["SDK_TEST_BUCKET"] = args.bucket
    if args.table:
        env["SDK_TEST_TABLE"] = args.table
    binary = "native" if args.experimental_native else "curl"
    subprocess.run([ROOT / "target" / binary], env=env, check=True, timeout=150)


if __name__ == "__main__":
    main()
