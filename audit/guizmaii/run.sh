#!/usr/bin/env bash
# Exercise the SDK with extra verification tests in a temporary workspace.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
# Boiler syncs Git-visible files only. This scratch index has no remote or history.
git init --quiet
cp -R "$root/sdk" .
cp "$root/package.lock" "$root/blood-lint.json" .
cp "$root/workspace.blood" .
mkdir -p tests/interop
cp -R "$root/tests/interop/fixtures" tests/interop/
cp -R "$root/models" .
cp "$root/tests/install-generated.sh" .

# The inventory test regenerates into an independent workspace on the worker.
mkdir -p regenerated/aws
cp blood-lint.json package.lock regenerated/
cp sdk/aws/*.blood regenerated/aws/
rm regenerated/aws/*_tests.blood
cp -R sdk/conformance regenerated/
cp "$here"/conformance/*.blood regenerated/conformance/
echo 'Workspace { members: ["aws", "aws/*", "conformance"], toolchain: "0.0.23" }' > regenerated/workspace.blood

for pkg in aws codegen; do
    cp "$here/$pkg"/*_tests.blood "sdk/$pkg/"
done

export BOILER_REMOTE=always
case " $* " in
    *" --seeds "*|*" --seed "*|*" --fuzz "*|*" --replay "*|*" --trace "*) blood test "$@" ;;
    *) blood test --timeout 300 "$@" ;;
esac
if [[ $# == 0 ]]; then
    blood check
    blood lint
    blood build aws.codegen.main -o "$work/generator"
fi
