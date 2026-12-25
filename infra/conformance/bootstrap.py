"""Initialize a separate, private backend and namespace from the pinned SSO deployment."""
import json
import os
from pathlib import Path
import secrets
import subprocess

ROOT = Path(__file__).resolve().parent
STATE = Path.home() / ".local/state/blood-aws/conformance"


def main():
    os.umask(0o077)
    STATE.mkdir(parents=True, exist_ok=True)
    original = json.loads((STATE.parent / "warptech/deployment.tfvars.json").read_text())
    env = dict(HOME=str(Path.home()), PATH=os.environ["PATH"], AWS_IGNORE_CONFIGURED_ENDPOINT_URLS="true")
    identity = json.loads(subprocess.check_output([
        "aws", "--profile", "warptech", "--region", "us-west-1", "sts", "get-caller-identity", "--output", "json"
    ], env=env))
    if identity["UserId"] != original["source_user_id"] or identity["Account"] != original["account_id"]:
        raise SystemExit("Unexpected provisioning identity.")
    source = {k: original[k] for k in ("account_id", "source_user_id", "source_role")}
    path = STATE / "deployment.tfvars.json"
    state = STATE / "terraform.tfstate"
    if path.exists():
        saved = json.loads(path.read_text())
        if any(saved[k] != v for k, v in source.items()) or saved["namespace"] == original["namespace"]:
            raise SystemExit("Conformance deployment does not match the pinned identity or namespace.")
    elif state.exists():
        raise SystemExit("Restore deployment.tfvars.json before using existing state.")
    else:
        with path.open("x") as output:
            json.dump(dict(source, namespace=secrets.token_hex(6)), output)
    subprocess.run(["terraform", "init", "-input=false", "-lockfile=readonly",
                    f"-backend-config=path={state}"], cwd=ROOT, env=env, check=True)


if __name__ == "__main__":
    main()
