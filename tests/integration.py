"""Create, exercise and delete a tagged S3 bucket and DynamoDB table in a test account."""
import argparse
from contextlib import ExitStack
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[1]
KEYS = ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN")
POLL_COUNT = 15


class Failed(Exception):
    """Only fixed, safe diagnostics may reach the terminal."""


class CommandFailed(Failed):
    pass


def invoke(label, cmd, env, timeout):
    try:
        result = subprocess.run(cmd, env=env, stdin=subprocess.DEVNULL, capture_output=True,
                                timeout=timeout, start_new_session=True, check=True)
    except subprocess.TimeoutExpired:
        raise Failed(f"{label} timed out") from None
    except (OSError, subprocess.CalledProcessError) as exc:
        if (label == "ses" and isinstance(exc, subprocess.CalledProcessError)
                and b"SES MessageRejected" in (exc.stderr or b"").splitlines()):
            raise CommandFailed("SES MessageRejected") from None
        raise CommandFailed(f"{label} failed") from None
    return result.stdout


class Run:
    def __init__(self, region, account, backend, env, namespace=""):
        self.region, self.account, self.backend = region, account, backend
        self.probe_dir = ROOT / "target"
        self.env = dict(env, AWS_REGION=region, AWS_DEFAULT_REGION=region,
                        AWS_CONFIG_FILE=os.devnull, AWS_SHARED_CREDENTIALS_FILE=os.devnull,
                        AWS_EC2_METADATA_DISABLED="true", AWS_MAX_ATTEMPTS="1", AWS_PAGER="")
        self.id = namespace + secrets.token_hex(16 - len(namespace) // 2)
        self.name = f"blood-aws-it-{self.id}"
        self.tag = {"Key": "BloodAwsRun", "Value": secrets.token_hex(16)}
        self.arn = f"arn:aws:dynamodb:{region}:{account}:table/{self.name}"
        self.table_id = None
        self.object_attempted = False
        self.cancelled = False
        self.cleaning = False
        self.cleanup_failed = False

    def cancel(self, *_):
        # Let the in-flight child finish under its timeout, even during cleanup.
        self.cancelled = True

    def checkpoint(self):
        if self.cancelled and not self.cleaning:
            raise Failed("cancelled")

    def aws(self, service, action, *args, timeout=15):
        self.checkpoint()
        cmd = ["aws", service, action, *args, "--region", self.region, "--output", "json",
               "--no-cli-pager", "--cli-connect-timeout", "5", "--cli-read-timeout", "10"]
        data = invoke(action, cmd, self.env, timeout)
        try:
            doc = json.loads(data or b"{}")
        except (ValueError, UnicodeError):
            raise Failed(f"invalid {action} reply") from None
        if not isinstance(doc, dict):
            raise Failed(f"invalid {action} reply")
        return doc

    def probe_environment(self, phase):
        return dict(self.env, SDK_DISPOSABLE_RUN=self.id, SDK_DISPOSABLE_ACCOUNT=self.account,
                    SDK_DISPOSABLE_BACKEND=self.backend, SDK_DISPOSABLE_PHASE=phase)

    def sdk(self, phase):
        self.checkpoint()
        env = self.probe_environment(phase)
        if phase == "s3":
            self.object_attempted = True
        invoke(f"SDK {phase}", [self.probe_dir / f"integration-{self.backend}"], env, 60)

    def check_bucket(self):
        result = self.aws("s3api", "get-bucket-tagging", "--bucket", self.name,
                          "--expected-bucket-owner", self.account)
        if result.get("TagSet") != [self.tag]:
            raise Failed("unverified bucket ownership")

    def check_table(self):
        deadline = time.monotonic() + 60
        for attempt in range(POLL_COUNT):
            if time.monotonic() >= deadline:
                break
            if attempt:
                time.sleep(3)
            # DescribeTable may report not found immediately after creation.
            try:
                result = self.aws("dynamodb", "describe-table", "--table-name", self.name)
            except CommandFailed:
                continue
            table = result.get("Table")
            if not isinstance(table, dict) or table.get("TableArn") != self.arn:
                raise Failed("unverified table ARN")
            if self.table_id and table.get("TableId") != self.table_id:
                raise Failed("table ID changed")
            if table.get("TableStatus") == "CREATING":
                continue
            if table.get("TableStatus") != "ACTIVE":
                raise Failed("unexpected table state")
            tags = self.aws("dynamodb", "list-tags-of-resource", "--resource-arn", self.arn)
            if tags.get("Tags") == [self.tag]:
                return
            if tags.get("Tags") != []:
                raise Failed("unverified table ownership")
        raise Failed("table or ownership tag never became ready")

    def create_bucket(self):
        config = {"LocationConstraint": self.region, "Tags": [self.tag]}
        self.aws("s3api", "create-bucket", "--bucket", self.name,
                 "--create-bucket-configuration", json.dumps(config))

    def delete_bucket(self):
        self.check_bucket()
        if self.object_attempted:
            self.sdk("clean-s3")
            self.check_bucket()
        self.remove_empty_bucket()

    def remove_empty_bucket(self):
        self.aws("s3api", "delete-bucket", "--bucket", self.name,
                 "--expected-bucket-owner", self.account)

    def create_table(self):
        result = self.aws("dynamodb", "create-table", "--table-name", self.name,
                          "--billing-mode", "PAY_PER_REQUEST", "--tags", json.dumps([self.tag]),
                          "--attribute-definitions", "AttributeName=pk,AttributeType=S",
                          "--key-schema", "AttributeName=pk,KeyType=HASH")
        table = result.get("TableDescription")
        if not isinstance(table, dict) or table.get("TableArn") != self.arn or not table.get("TableId"):
            raise Failed("invalid create-table reply")
        self.table_id = table["TableId"]

    def remove_table(self):
        self.aws("dynamodb", "delete-table", "--table-name", self.name)

    def delete_table(self):
        self.check_table()
        self.remove_table()
        self.aws("dynamodb", "wait", "table-not-exists", "--table-name", self.name, timeout=90)

    def cleanup(self, resource, delete):
        self.cleaning = True
        try:
            delete()
        except Failed as error:
            self.cleanup_failed = True
            print(f"Check {resource} {self.name} manually ({error}). "
                  f"Verify BloodAwsRun={self.tag['Value']} before removing anything.", file=sys.stderr)

    def execute(self):
        self.sdk("identity")
        print(f"Disposable bucket and table {self.name} in {self.region} using {self.backend}", flush=True)
        with ExitStack() as cleanup:
            # Register before dispatch. Even a timeout can mean AWS committed the create.
            self.checkpoint()
            cleanup.callback(self.cleanup, "table", self.delete_table)
            self.create_table()

            self.checkpoint()
            cleanup.callback(self.cleanup, "bucket", self.delete_bucket)
            self.create_bucket()
            self.check_bucket()
            self.sdk("s3")
            self.check_table()
            self.sdk("dynamodb")
        if self.cleanup_failed or self.cancelled:
            raise Failed("cleanup incomplete" if self.cleanup_failed else "cancelled")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--create-disposable-resources", action="store_true", required=True,
                        help="allow billable writes and cleanup")
    parser.add_argument("--region", required=True)
    parser.add_argument("--account-id", required=True, help="expected 12-digit test account")
    parser.add_argument("--namespace", default="", help="12 hex digits reserved for a restricted test role")
    parser.add_argument("--experimental-native", action="store_true",
                        help="opt into unaudited native TLS and cryptography")
    args = parser.parse_args(argv)
    if args.namespace and not re.fullmatch(r"[0-9a-f]{12}", args.namespace):
        parser.error("expected 12 lowercase hex digits for the test namespace")
    if not re.fullmatch(r"[0-9]{12}", args.account_id):
        parser.error("expected a 12-digit account ID")
    # In us-east-1 S3 can return 200 for an already owned bucket and reset its ACL.
    if args.region == "us-east-1" or not re.fullmatch(r"(af|ap|ca|eu|il|me|mx|sa|us)-[a-z]+-[0-9]+", args.region):
        parser.error("use a commercial AWS region other than us-east-1")
    env = {key: os.environ.get(key, "") for key in KEYS}
    if not all(value.strip() for value in env.values()):
        parser.error("export temporary credentials including AWS_SESSION_TOKEN")
    backend = "experimental-native" if args.experimental_native else "curl"
    if not os.access(ROOT / "target" / f"integration-{backend}", os.X_OK):
        parser.error("run make integration-build first")
    if not shutil.which("aws"):
        parser.error("install AWS CLI v2 with CreateBucket tagging support")
    env["PATH"] = os.environ.get("PATH", os.defpath)
    run = Run(args.region, args.account_id, backend, env, args.namespace)
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, run.cancel)
    try:
        run.execute()
    except Failed as error:
        print(f"Integration failed ({error})", file=sys.stderr)
        return 1
    print("S3 and DynamoDB probes and cleanup passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
