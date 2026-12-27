#!/usr/bin/env bash
# Stage the benchmark as a release-mode test so the client and peer run together on Boiler.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
git init --quiet
cp -R "$root/sdk" .
cp "$root"/{workspace.blood,package.lock,blood-lint.json} .
cp "$here"/bench_tests.blood sdk/probe/
cp "$here"/bench.py sdk/transport/

export BOILER_REMOTE=always
blood test --release --show-output --timeout 120 sdk/probe/bench_tests.blood
