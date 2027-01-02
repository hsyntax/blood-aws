"""Install/remove the local role profile or run the opt-in disposable probes."""
import argparse
import configparser
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

from bootstrap import ROOT, STATE

PROFILE = "blood-aws-test"
REGION = "us-west-1"
ROLE = "BloodAwsIntegrationTest"


def update_profile(path, account, install):
    if path.is_symlink() or not path.is_file():
        raise SystemExit("Expected a regular AWS configuration file.")
    old = path.read_bytes()
    config = configparser.RawConfigParser()
    config.read_string(old.decode())
    if config.get("profile warptech", "sso_account_id") != account:
        raise SystemExit("The warptech profile account changed.")
    section = f"profile {PROFILE}"
    block = f"""
[{section}]
source_profile = warptech
role_arn = arn:aws:iam::{account}:role/{ROLE}
role_session_name = {PROFILE}
duration_seconds = 3600
region = {REGION}
""".encode()
    exists = config.has_section(section)
    _, found, tail = old.partition(block)
    matches = found and (not tail.strip() or tail.lstrip().startswith(b"["))
    if install:
        if matches:
            return
        if exists:
            raise SystemExit("Refusing to overwrite an existing profile.")
        new = old + block
    else:
        if not exists:
            return
        if not matches:
            raise SystemExit("Profile was edited. Remove the test profile manually.")
        new = old.replace(block, b"", 1)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        f.write(new)
    staged = Path(f.name)
    try:
        if path.read_bytes() != old:
            raise SystemExit("AWS configuration changed during the update.")
        staged.replace(path)
    finally:
        staged.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["install", "remove", "verify", "integration"])
    parser.add_argument("--create-disposable-resources", action="store_true")
    args = parser.parse_args()
    if (args.action == "integration") != args.create_disposable_resources:
        parser.error("only integration requires --create-disposable-resources")
    settings = json.loads((STATE / "deployment.tfvars.json").read_text())
    account = settings["account_id"]
    if args.action in ("install", "remove"):
        update_profile(Path.home() / ".aws/config", account, args.action == "install")
        return
    # Resolve only the named profile, then verify the exact exported session.
    env = dict(HOME=str(Path.home()), PATH=os.environ["PATH"], AWS_REGION=REGION,
               AWS_EC2_METADATA_DISABLED="true", AWS_IGNORE_CONFIGURED_ENDPOINT_URLS="true")
    creds = json.loads(subprocess.check_output(
        ["aws", "configure", "export-credentials", "--profile", PROFILE, "--format", "process"], env=env))
    env.update(AWS_ACCESS_KEY_ID=creds["AccessKeyId"], AWS_SECRET_ACCESS_KEY=creds["SecretAccessKey"],
               AWS_SESSION_TOKEN=creds["SessionToken"], AWS_CONFIG_FILE=os.devnull, AWS_SHARED_CREDENTIALS_FILE=os.devnull)
    identity = json.loads(subprocess.check_output(["aws", "sts", "get-caller-identity", "--output", "json"], env=env))
    if identity["Arn"] != f"arn:aws:sts::{account}:assumed-role/{ROLE}/{PROFILE}":
        raise SystemExit("Unexpected test session. Refusing to proceed.")
    print(f"Verified {PROFILE} in {REGION}", flush=True)
    if args.action == "integration":
        command = [sys.executable, str(ROOT.parents[1] / "tests/conformance/integration.py"), "--region", REGION,
                   "--account-id", account, "--namespace", settings["namespace"], "--create-disposable-resources"]
        os.execve(sys.executable, command, env)


if __name__ == "__main__":
    main()
