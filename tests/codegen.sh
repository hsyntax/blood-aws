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

"$generator" sts
test -f aws/sts/generated/assume_role.blood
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
echo 'Codegen bootstrap, selective generation, drift and digest checks passed'
