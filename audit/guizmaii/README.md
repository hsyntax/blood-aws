# Generated SDK verification

From the repository root with Blood 0.0.23 and libcurl development headers,
run the offline checks with the following commands.

```sh
make verify
make models
make properties TRIALS=100 SEED=73603
make check-generated
```

The driver stages the current SDK with additional tests in a temporary
workspace. With the Boiler shim it requires remote execution. CI uses a
standalone Blood binary in an isolated runner. The generator, client
checks and Git consumer build run inside the test environment. The nested
compiler uses a separate store so it cannot silently check the parent
workspace. The suite requires no AWS credentials.

## Evidence

- [Inventory](codegen/inventory_tests.blood) hashes each locked model,
  checks its protocol and version, and compares planned operations with
  the operation shapes, including those attached through resources. Each
  pinned file contains one service. A skip, missing or extra operation,
  duplicate method name, inconsistent second render or stale client file
  fails the test. Upload and stream helpers must follow their original
  operation. All 1,475 operations across eleven pinned services are
  generated into a new workspace and checked together.
- [Endpoint checks](conformance/endpoint_tests.blood) execute 1,309 cases
  on model rules and again on the fresh packages. They also exercise 411
  modeled operation inputs and check reachability for all 1,475 operations.
- [Twelve Go SDK comparisons](interop.md) exercise all six protocols in
  the pinned services. [The REST suite](rest.md) adapts 29 Smithy cases
  and checks two additional generated XML operations. The generator now
  supports attributes on synthesized XML roots and nested string lists.
  It still refuses sparse inner lists, nested maps and custom inner item
  names. These checks sample the specifications.
- [The planner tests](planner.md) cover exact protocol trait identity,
  binding locations, identifier collisions and deterministic rendering.
  Unknown traits cannot claim an AWS protocol by sharing its local name.
- [The runtime models](aws/lifecycle_tests.blood) explore 256 four-step
  cursor traces with both strings and maps, including reordered keys.
  Every trace over this finite token set terminates. A separate model
  checks 126 retry configurations. The [generated client tests](../../sdk/codegen/replay_tests.blood)
  exercise caller-supplied EC2 tokens and Lambda DryRun through the real
  request encoder.
- The [consumer test](../../tests/install-generated.sh) builds a fresh Git
  consumer with the runtime, curl transport and three service packages.
  The generator and model checker stay out of the consumer lockfile.

## Live AWS

The following explicit opt-in requires the [restricted deployment](../../infra/warptech/README.md)
and the local CLI profile `blood-aws-test`. Run it only on trusted source.

```sh
python3 tests/generated_inventory.py --live
```

On 2026-12-26 the generated SDK passed STS GetCallerIdentity, EC2
DescribeInstances and Lambda ListFunctions in us-west-1. The launcher
built a fresh binary on Boiler before obtaining temporary credentials
locally. It verified the account, role and session, then compared the
identity and the first page of each inventory against independent AWS CLI
calls. The inventory comparisons use sorted identifiers or function names,
with five requested results per service. They do not exercise writes,
full pagination, streaming or other regions. A changing inventory can
produce a mismatch. The previous SDK's live results are recorded
[separately](../../selective/docs/conformance.md).
