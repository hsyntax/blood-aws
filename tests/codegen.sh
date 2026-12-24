#!/bin/sh
# Exercise the generator as a maintainer would, starting without SDK sources.
set -eu
generator="$PWD/target/codegen"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
cp -R models "$root/"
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
test ! -e aws
python3 - <<'CHECK'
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
    "dynamodb": 62, "ec2": 869, "lambda": 99, "s3": 115, "sts": 15,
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
    expect_failure example-api
    grep -q 'unsupported service' report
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
test ! -e aws/lambda
"$generator" --check ec2
"$generator" lambda
test -f aws/lambda/generated/invoke.blood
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
echo 'Codegen bootstrap, selective generation, drift and digest checks passed'
