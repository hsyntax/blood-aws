# Isolated generator baseline

This directory contains a subset of
[guizmaii-opensource/blood-aws 1.0.0](https://github.com/guizmaii-opensource/blood-aws/tree/0dba515f041e0038d2b4e97ae1ecf1697a3bf86b).
The SDK and its generator use separate workspaces and do not import this code.
The upstream generator reads waiter expressions through the runtime. Its
tests also use twelve generated clients and the S3 transfer package. Keeping
those fixtures here lets us run the original tests offline.

The local workspace manifest selects the imported packages. The original
[license](LICENSE), [notice](NOTICE), lint configuration and Blood package
sources are unchanged. The CRT bindings, examples, scripts and workflows
are excluded. Upstream generated its fixtures with AWS model revision
`b62fee37db08daa9e8155b8217b59c755bf40ea0`.

## Reproduce the snapshot

From this directory, compare the imported files with the pinned Git objects.
The two local files are excluded from the comparison.

```sh
set -eu
rev=0dba515f041e0038d2b4e97ae1ecf1697a3bf86b
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git init -q "$work/src"
git -C "$work/src" fetch --depth=1 https://github.com/guizmaii-opensource/blood-aws.git "$rev"
mkdir "$work/files"
git -C "$work/src" archive "$rev" LICENSE NOTICE blood-lint.json codegen conformance aws ':!aws/crt' > "$work/src.tar"
tar xf "$work/src.tar" -C "$work/files"
diff -ru -x README.md -x workspace.blood "$work/files" .
```

## Run the upstream baseline on Blood Boiler

From this directory with the Boiler shim on PATH and Blood 0.0.23 installed,
run the following. The executable is a build check only. No AWS access or
account configuration is needed by the tests.

```sh
export BOILER_REMOTE=always
blood test
blood check
blood lint
mkdir -p target
blood build aws.codegen.main -o target/aws-codegen
```
