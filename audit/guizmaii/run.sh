#!/usr/bin/env bash
# Keep overlays and test data outside the SDK and upstream source trees.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
# Boiler syncs Git-visible files only. This scratch index has no remote or history.
git init --quiet
cp -R "$root/vendor/guizmaii/"{aws,codegen,conformance,workspace.blood,blood-lint.json} .
patch --batch --forward -s -F0 -p1 < "$here/protocol-ids.patch"
patch --batch --forward -s -F0 -p1 < "$here/ec2-pin.patch"
cp "$root/codegen/package.lock" .
cp -R "$root/aws/interop/fixtures" .
cp -R "$root/models" .

# The inventory test regenerates into an independent workspace on the worker.
mkdir -p regenerated/aws
cp blood-lint.json regenerated/
cp aws/*.blood regenerated/aws/
rm regenerated/aws/*_tests.blood
cp -R conformance regenerated/
cp "$here"/conformance/*.blood regenerated/conformance/
echo 'Workspace { members: ["aws", "aws/*", "conformance"], toolchain: "0.0.23" }' > regenerated/workspace.blood

sed -i '/^    test_deps: \[/a\        Dep { name: "verify", source: .Blood }' codegen/package.blood
sed -i '/^    test_caps:/a\    test_deps: [Dep { name: "verify", source: .Blood }]' aws/package.blood
for pkg in aws codegen; do
    cp "$here/$pkg"/*_tests.blood "$pkg/"
done

export BOILER_REMOTE=always
blood test --timeout 180 "$@"
if [[ $# == 0 ]]; then
    blood check
    blood lint
    blood build aws.codegen.main -o "$work/generator"
fi
