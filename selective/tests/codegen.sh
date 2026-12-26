#!/bin/sh
# Exercise the generator as a maintainer would, starting without SDK sources.
set -eu
generator="$PWD/target/codegen"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
cp -RL models "$root/"
cd "$root"
expect_failure() {
    if "$generator" "$@" >report 2>&1; then
        echo "Unexpected success for codegen $*" >&2
        exit 1
    fi
}

# Inventory must work without the SDK tree, and must leave it absent.
"$generator" --inventory >inventory.json
"$generator" --inventory >again.json
cmp inventory.json again.json
"$generator" --inventory lambda >lambda.json
expect_failure --inventory --check
expect_failure --inventory missing
"$generator" --coverage >coverage.json
"$generator" --coverage >again.json
cmp coverage.json again.json
"$generator" --coverage lambda >lambda-coverage.json
expect_failure --coverage --check
expect_failure --inventory --coverage
expect_failure --coverage missing
test ! -e aws
python3 - <<'CHECK'
from collections import Counter
import hashlib
import json
from pathlib import Path

def read(name):
    return json.loads(Path(name).read_text())

lock = read("models/models.lock")
report = read("inventory.json")
assert report["revision"] == lock["revision"]
services = {s["service"]: s for s in report["services"]}
assert read("lambda.json")["services"] == [services["lambda"]]
assert {k: len(v["operations"]) for k, v in services.items()} == {
    "dynamodb": 62, "ec2": 869, "kms": 56, "lambda": 99, "s3": 115,
    "secretsmanager": 26, "ses": 71, "ssm": 154, "sso": 4, "ssooidc": 4, "sts": 15,
}
streams = set()
for pin in lock["models"]:
    ops = services[pin["service"]]["operations"]
    assert [o["id"] for o in ops] == sorted({o["id"] for o in ops})
    assert {o["id"].split("#")[1] for o in ops if o["selected"]} == set(pin["operations"])
    assert all(o["replay"] != "Unreviewed" for o in ops if o["selected"])
    streams.update(o["id"] for o in ops if o["event_stream"])
assert streams == {"com.amazonaws.s3#SelectObjectContent", "com.amazonaws.lambda#InvokeWithResponseStream"}
assert services["dynamodb"]["exclusive_unions"] == [
    "com.amazonaws.dynamodb#WriteRequest", "com.amazonaws.dynamodb#TransactWriteItem",
]

coverage = read("coverage.json")
assert coverage["revision"] == lock["revision"]
rows = []
for service in coverage["services"]:
    inventory = services[service["service"]]["operations"]
    operations = service["operations"]
    rows.extend(operations)
    assert [(o["id"], o["selected"], o["replay"]) for o in operations] == [
        (o["id"], o["selected"], o["replay"]) for o in inventory
    ]
    if service["service"] == "lambda":
        assert all(o["selected"] for o in operations if o["method"] == "GET")
        scoped = read("lambda-coverage.json")
        assert scoped["services"] == [service] and scoped["summary"] == service["summary"]
summary = coverage["summary"]
assert summary["total"] == len(rows) == 1475
assert summary["selected"] == sum(o["selected"] for o in rows) == sum(len(p["operations"]) for p in lock["models"])
assert summary["unreviewed"] == sum(o["replay"] == "Unreviewed" for o in rows)
assert summary["candidates"] == sum(o["status"] == "candidate" for o in rows) == 0
assert summary["blocked"] == sum(o["status"] == "blocked" for o in rows) == len(rows) - summary["selected"]
assert all((o["status"] == "selected") == o["selected"] for o in rows)
assert all((o["status"] == "blocked") == bool(o["blockers"]) for o in rows)
assert {o["id"] for o in rows if any(b["code"] == "event_stream" for b in o["blockers"])} == streams
counts = Counter(code for o in rows for code in {b["code"] for b in o["blockers"]})
assert {b["code"]: b["count"] for b in summary["blockers"]} == counts

# Technical eligibility must never grant a replay policy.
# Rename a supported operation in a temporary pin to give it a fresh ID.
probe = Path("candidate/models")
probe.mkdir(parents=True)
pin = next(p for p in lock["models"] if p["service"] == "lambda")
data = Path("models/lambda.json").read_bytes().replace(b"com.amazonaws.lambda#GetAlias", b"com.amazonaws.lambda#ProbeGetAlias")
(probe / "lambda.json").write_bytes(data)
pin["sha256"] = hashlib.sha256(data).hexdigest()
pin["operations"].remove("GetAlias")
(probe / "models.lock").write_text(json.dumps(lock))

# Adding a model for inventory must not enable a new service in the SDK.
extra = Path("inspect/models")
extra.mkdir(parents=True)
source = json.dumps({"smithy": "2.0", "shapes": {
    "new#Example": {"type": "service", "version": "1", "traits": {"aws.protocols#restJson1": {}},
                    "operations": [{"target": "other#Read"}]},
    "other#Read": {"type": "operation"},
}}).encode()
(extra / "example-api.json").write_bytes(source)
(extra / "models.lock").write_text(json.dumps({"revision": lock["revision"], "models": [{
    "service": "example-api", "shape": "new#Example", "protocol": "restJson1", "version": "1",
    "sha256": hashlib.sha256(source).hexdigest(), "operations": [],
}]}))
CHECK
(
    cd inspect
    "$generator" --inventory example-api >example.json
    grep -q 'other#Read' example.json
    "$generator" --coverage example-api >coverage.json
    grep -q 'other#Read' coverage.json
    expect_failure example-api
    grep -q 'unsupported service' report
    test ! -e aws
)

(
    cd candidate
    "$generator" --coverage lambda >report.json
    python3 - <<'CANDIDATE'
import json
from pathlib import Path

ops = json.loads(Path("report.json").read_text())["services"][0]["operations"]
op = next(o for o in ops if o["id"] == "com.amazonaws.lambda#ProbeGetAlias")
assert op["status"] == "candidate" and op["replay"] == "Unreviewed"
path = Path("models/models.lock")
lock = json.loads(path.read_text())
next(p for p in lock["models"] if p["service"] == "lambda")["operations"].append("ProbeGetAlias")
path.write_text(json.dumps(lock))
CANDIDATE
    expect_failure lambda
    grep -q 'unreviewed replay policy' report
    test ! -e aws
)

"$generator" sts
grep -q 'pub mfa: Option<Mfa>' aws/sts/generated/assume_role.blood
test -f aws/sts/generated/assume_role_with_web_identity.blood
file=aws/sts/generated/xml.blood
test -f "$file"
grep -q 'pub struct Credentials' "$file"
grep -q 'pub struct AssumedRoleUser' "$file"
grep -q 'validate_credentials(move value)' "$file"
echo '// changed' >>"$file"
expect_failure --check sts
grep -q "$file needs regeneration" report
"$generator" sts
test ! -e aws/s3
test ! -e aws/dynamodb
"$generator" --check sts
test ! -e aws/ec2
test ! -e aws/lambda
"$generator" ec2
test -f aws/ec2/generated/run_instances.blood
for operation in describe_vpcs describe_subnets describe_network_interfaces describe_route_tables describe_volumes; do
    test -f "aws/ec2/generated/$operation.blood"
done
test ! -e aws/lambda
"$generator" --check ec2
"$generator" lambda
test -f aws/lambda/generated/invoke.blood
test -f aws/lambda/generated/get_function_concurrency.blood
test -f aws/lambda/generated/list_tags.blood
test -f aws/lambda/generated/list_layers.blood
test -f aws/lambda/generated/read_types.blood
for operation in get_account_settings get_function_url_config get_layer_version get_layer_version_by_arn \
    get_layer_version_policy list_function_url_configs list_layer_versions; do
    test -f "aws/lambda/generated/$operation.blood"
done
test -f aws/core/generated/lambda_endpoints_tests.blood
routes=aws/core/generated/lambda_endpoints.blood
echo '// changed' >>"$routes"
expect_failure --check lambda
grep -q "$routes needs regeneration" report
"$generator" sts
grep -q '// changed' "$routes"
"$generator" lambda
"$generator" --check lambda

# Simulate a reviewed digest update. Unsupported semantics must fail even
# with a valid checksum and before a single source file can be written.
python3 - "$generator" <<'DRIFT'
import hashlib
import json
import subprocess
import sys
from pathlib import Path

root = Path("drift")
(root / "models").mkdir(parents=True)
lock = json.loads(Path("models/models.lock").read_text())
pin = next(p for p in lock["models"] if p["service"] == "lambda")
for change, expected in [
    ("auth", "unsupported REST JSON read trait"),
    ("signing", "unsupported Lambda service trait"),
    ("write", "expected read-only GET"),
    ("pagination", "invalid page member"),
    ("endpoint", "endpoint conformance failure at test index 0"),
    ("redirect", "unsupported Lambda endpoint template"),
    ("missing_pages", "missing ListFunctionUrlConfigs pagination"),
]:
    model = json.loads(Path("models/lambda.json").read_text())
    service = model["shapes"][pin["shape"]]["traits"]
    operation = model["shapes"]["com.amazonaws.lambda#ListLayers"]["traits"]
    if change == "auth":
        operation["smithy.api#auth"] = []
    elif change == "signing":
        service["smithy.api#optionalAuth"] = {}
    elif change == "write":
        operation["smithy.api#http"]["method"] = "POST"
    elif change == "pagination":
        operation["smithy.api#paginated"]["items"] = "NextMarker"
    elif change == "redirect":
        # A coordinated change can pass the model's own endpoint cases.
        for key in ["smithy.rules#endpointRuleSet", "smithy.rules#endpointTests"]:
            service[key] = json.loads(json.dumps(service[key]).replace("https://lambda.", "https://redirect."))
    elif change == "missing_pages":
        del model["shapes"]["com.amazonaws.lambda#ListFunctionUrlConfigs"]["traits"]["smithy.api#paginated"]
    else:
        case = service["smithy.rules#endpointTests"]["testCases"][0]
        case["expect"]["endpoint"]["url"] = "https://example.invalid"
    data = json.dumps(model).encode()
    pin["sha256"] = hashlib.sha256(data).hexdigest()
    (root / "models/lambda.json").write_bytes(data)
    (root / "models/models.lock").write_text(json.dumps(lock))
    result = subprocess.run([sys.argv[1], "lambda"], cwd=root, capture_output=True, text=True)
    assert result.returncode and expected in result.stderr, (change, result.stderr)
    assert not (root / "aws").exists()

for service, operation in [("sso", "GetRoleCredentials"), ("ssooidc", "CreateToken")]:
    pin = next(p for p in lock["models"] if p["service"] == service)
    for change, expected in [
        ("auth", "unexpected IAM Identity Center authentication"),
        ("route", "unsupported IAM Identity Center operation"),
        ("binding", "unexpected SSO smithy.api#httpHeader" if service == "sso" else "unsupported SSO binding"),
    ]:
        model = json.loads(Path(f"models/{service}.json").read_text())
        shapes = model["shapes"]
        op = shapes[f"com.amazonaws.{service}#{operation}"]
        request = shapes[op["input"]["target"]]["members"]
        if change == "auth":
            op["traits"]["smithy.api#auth"] = ["aws.auth#sigv4"]
        elif change == "route":
            op["traits"]["smithy.api#http"]["uri"] = "/redirect"
        elif service == "sso":
            request["accessToken"]["traits"]["smithy.api#httpHeader"] = "x-other"
        else:
            del shapes[request["clientSecret"]["target"]]["traits"]["smithy.api#sensitive"]
        data = json.dumps(model).encode()
        pin["sha256"] = hashlib.sha256(data).hexdigest()
        (root / f"models/{service}.json").write_bytes(data)
        (root / "models/models.lock").write_text(json.dumps(lock))
        result = subprocess.run([sys.argv[1], service], cwd=root, capture_output=True, text=True)
        assert result.returncode and expected in result.stderr, (service, change, result.stderr)
        assert not (root / "aws").exists()
DRIFT
cases=aws/runtime/generated/lambda_replay_tests.blood
echo '// changed' >>"$cases"
expect_failure --check lambda
grep -q "$cases needs regeneration" report
"$generator" --check ec2
"$generator" lambda
"$generator" --check lambda
"$generator"
"$generator" --check
cases=aws/runtime/generated/s3_replay_tests.blood
echo '// changed' >>"$cases"
expect_failure --check s3
grep -q "$cases needs regeneration" report
"$generator" sts
grep -q '// changed' "$cases"
"$generator" s3
"$generator" --check
grep -q 'pub enum WriteRequest' aws/dynamodb/generated/unions.blood
grep -q 'pub enum TransactWriteItem' aws/dynamodb/generated/unions.blood
file=aws/dynamodb/generated/client.blood
echo '// changed' >>"$file"
expect_failure --check dynamodb
grep -q "$file needs regeneration" report
"$generator" dynamodb
"$generator" --check
file=aws/sts/generated/get_caller_identity.blood
echo '// changed' >>"$file"
expect_failure --check
grep -q 'needs regeneration' report
"$generator" s3
grep -q '// changed' "$file"
"$generator" sts
"$generator" --check
touch aws/s3/generated/stale.blood
expect_failure --check
grep -q 'unexpected generated source' report
rm aws/s3/generated/stale.blood
echo ' ' >>models/s3.json
expect_failure
grep -q 'digest mismatch' report
expect_failure --inventory
grep -q 'digest mismatch' report
expect_failure --coverage
grep -q 'digest mismatch' report
echo 'Codegen bootstrap, selective generation, drift and digest checks passed'
