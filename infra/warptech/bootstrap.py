"""Pin one SSO session identity and configure a private local Terraform backend."""
import json
import os
from pathlib import Path
import re
import secrets
import subprocess

ROOT = Path(__file__).resolve().parent
STATE = Path.home() / ".local/state/blood-aws/warptech"


def aws(*args):
    return subprocess.check_output(["aws", "--profile", "warptech", *args], text=True).strip()


def main():
    os.umask(0o077)
    os.environ["AWS_IGNORE_CONFIGURED_ENDPOINT_URLS"] = "true"
    os.environ["AWS_PAGER"] = ""
    STATE.mkdir(parents=True, exist_ok=True)
    path = STATE / "deployment.tfvars.json"
    account = aws("configure", "get", "sso_account_id")
    identity = json.loads(aws("sts", "get-caller-identity", "--output", "json"))
    match = re.fullmatch(r"arn:aws:sts::(\d{12}):assumed-role/(AWSReservedSSO_AdministratorAccess_[a-f0-9]{16})/[^/]+", identity["Arn"])
    if not match or match[1] != account or identity["Account"] != account:
        raise SystemExit("Expected the warptech SSO administrator in its configured account.")
    pinned = dict(account_id=account, source_role=match[2], source_user_id=identity["UserId"])
    if path.exists():
        saved = json.loads(path.read_text())
        if any(saved[key] != value for key, value in pinned.items()):
            raise SystemExit("Existing deployment is pinned to a different account or identity.")
    else:
        if (STATE / "terraform.tfstate").exists():
            raise SystemExit("Restore deployment.tfvars.json before using the existing state.")
        with path.open("x") as f:
            json.dump(dict(pinned, namespace=secrets.token_hex(6)), f)
    subprocess.run(["terraform", "init", "-input=false", "-lockfile=readonly",
                    f"-backend-config=path={STATE / 'terraform.tfstate'}"], cwd=ROOT, check=True)


if __name__ == "__main__":
    main()
