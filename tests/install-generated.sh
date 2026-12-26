#!/usr/bin/env bash
# Smoke test package resolution from a clean Git consumer. When run by the
# audit, the temporary Git repository and the compiler both live on Boiler.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
unset BLOOD_DB
if [[ ${1:-} == --release ]]; then
    version=$(sed -n 's/.*version: "\([^"]*\)".*/\1/p' sdk/aws/package.blood)
    git tag --points-at HEAD | grep -Fx "v$version"
    source="url: \"https://github.com/hsyntax/blood-aws.git\", tag: \"v$version\""
    example=sdk/probe/main.blood
else
    if [[ -x /opt/blood/bin/blood ]]; then export PATH="/opt/blood/bin:$PATH"; fi
    export BLOOD_PKG_ALLOW_LOCAL=1
    git init -q "$work/repo"
    cp -R sdk "$work/repo/"
    cp workspace.blood "$work/repo/workspace.blood"
    git -C "$work/repo" add .
    git -C "$work/repo" -c user.name=fixture -c user.email=fixture@example.invalid commit -qm fixture
    source="url: \"file://$work/repo\", rev: \"$(git -C "$work/repo" rev-parse HEAD)\""
    example=sdk/probe/main.blood
fi
mkdir "$work/consumer"
cp "$example" "$work/consumer/main.blood"
cd "$work/consumer"
cat >package.blood <<MANIFEST
Package {
    name: "inventory"
    entry: "inventory.main"
    deps: [
        Dep { name: "aws", source: .Git { $source, path: "sdk/aws" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.curl", source: .Git { $source, path: "sdk/transport" }, caps: [.Clock, .Env, .Random], allow_ffi: true }
        Dep { name: "aws.sts", source: .Git { $source, path: "sdk/aws/sts" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.lambda", source: .Git { $source, path: "sdk/aws/lambda" }, caps: [.Clock, .Env, .Random] }
        Dep { name: "aws.ec2", source: .Git { $source, path: "sdk/aws/ec2" }, caps: [.Clock, .Env, .Random] }
    ]
}
MANIFEST
blood pkg lock
if grep -Eq 'name: "(verify|aws.codegen)"' package.lock; then exit 1; fi
blood build inventory.main -o "$work/probe"
