"""Read-only first-page checks against the restricted Warp Tech test role."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tests/conformance"))
from conformance import Failed, invoke, session


def digest(items):
    return hashlib.sha256("\n".join(sorted(items)).encode()).hexdigest()


def verify(binary):
    deployment = Path.home() / ".local/state/blood-aws/warptech/deployment.tfvars.json"
    account = json.loads(deployment.read_text())["account_id"]
    args = argparse.Namespace(warptech=True, warptech_fixtures=False, profile="blood-aws-test",
                              region="us-west-1", role="BloodAwsIntegrationTest", account_id=account)
    env = session(args)
    arn = f"arn:aws:sts::{account}:assumed-role/{args.role}/{args.profile}"
    result = subprocess.run([binary], capture_output=True, timeout=100, text=True,
                            env=dict(env, EXPECTED_ARN=arn))
    if result.returncode:
        raise Failed(f"generated probe failed (exit {result.returncode})")

    def reference(service, operation, params):
        return json.loads(invoke(operation, ["aws", service, operation, "--no-paginate",
            "--cli-input-json", json.dumps(params), "--output", "json"], env, 35))

    ec2 = reference("ec2", "describe-instances", {"MaxResults": 5})
    functions = reference("lambda", "list-functions", {"MaxItems": 5})
    ids = [i["InstanceId"] for r in ec2["Reservations"] for i in r["Instances"]]
    names = [f["FunctionName"] for f in functions["Functions"]]
    expected = ["GetCallerIdentity ok", "DescribeInstances " + digest(ids), "ListFunctions " + digest(names)]
    if result.stdout.splitlines() != expected:
        raise Failed("generated results differ from AWS CLI")
    print("Passed STS GetCallerIdentity, EC2 DescribeInstances and Lambda ListFunctions (us-west-1)")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", required=True, action="store_true")
    parser.parse_args()
    try:
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "inventory"
            subprocess.run(["blood", "build", "inventory.main", "-o", binary],
                           cwd=ROOT, env=dict(os.environ, BOILER_REMOTE="always"), check=True)
            verify(binary)
    except Failed as exc:
        raise SystemExit(str(exc)) from None
