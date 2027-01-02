# Generated SDK verification

From the repository root with Blood 0.0.28 and libcurl development headers,
run the offline checks with the following commands.

```sh
make verify
make models
make properties TRIALS=100 SEED=73603
make check-generated
```

The [verification script](../../tests/verify.sh) stages the SDK in a temporary
workspace for consumer builds and checks against freshly generated clients.
The runtime and planner tests also run directly with `blood test`.
The verification script and the model and property targets require remote
execution when using the Boiler shim. CI uses a standalone Blood binary
in an isolated runner. The generator, client
checks and Git consumer build run inside the test environment. The nested
compiler uses a separate store so it cannot silently check the parent
workspace. The suite requires no AWS credentials.

When staging a pinned compiler on a worker, set `BLOOD_TEST_COMPILER` to
its absolute `blood` path inside the job. Both the regenerated clients and
the Git consumer then use that compiler. The outer test must also run
with the workspace's pinned toolchain.

## Evidence

- [Inventory](../../tests/generated/inventory_tests.blood) hashes each locked model,
  checks its protocol and version, and compares planned operations with
  the operation shapes, including those attached through resources. Each
  pinned file contains one service. A skip, missing or extra operation,
  duplicate method name, inconsistent second render or stale client file
  fails the test. Upload and stream helpers must follow their original
  operation. All 1,475 operations across eleven pinned services are
  generated into a new workspace and checked together. The audit also
  generates tests in that workspace for every enum and operation-specific
  classifier. They round-trip all modeled wire strings, require a native
  variant for each and check unknown enum values and service codes.
- [Enum models](../../sdk/codegen/native_enum_tests.blood) explore protocol,
  direction and wire values. [Classifier models](../../sdk/codegen/error_classifiers_tests.blood)
  check payloads, unrecognized codes, non-service failures and the scope
  of the 44 supplemental EC2 mappings. [Generated validation tests](../../sdk/codegen/generated_validation_tests.blood)
  cover numeric bounds and S3 continuation tokens. Event messages and
  duplex responses are outside the generated numeric checks.
- [Endpoint checks](../../tests/generated/conformance/endpoint_tests.blood) execute 1,309 cases
  on model rules and again on the fresh packages. They also exercise 411
  modeled operation inputs and check reachability for all 1,475 operations.
- [99 Go SDK recordings across 82 operations](interop.md) exercise all six protocols in
  the pinned services. [The REST suite](rest.md) adapts 29 Smithy cases
  and checks two additional generated XML operations. The generator now
  supports attributes on synthesized XML roots and nested string lists.
  It still refuses sparse inner lists, nested maps and custom inner item
  names. These checks sample the specifications.
- [The planner tests](planner.md) cover exact protocol trait identity,
  binding locations, identifier collisions and deterministic rendering.
  Unknown traits cannot claim an AWS protocol by sharing its local name.
- [The runtime models](../../sdk/aws/lifecycle_tests.blood) explore 256 four-step
  cursor traces with both strings and maps, including reordered keys.
  Every trace over this finite token set terminates. A separate model
  checks 168 retry configurations across the default and three explicit
  strategies. The [budget tests](../../sdk/aws/budget_tests.blood) exercise
  deadlines, backoff and per-call response limits.
  The [generated client tests](../../sdk/codegen/replay_tests.blood)
  exercise caller-supplied EC2 tokens and Lambda DryRun through the real
  request encoder.
- [Protected errors](../../sdk/codegen/protected_errors_tests.blood) cover 36
  combinations of service, rendering path and incoming error code. A
  [fresh-client check](../../tests/generated/conformance/protected_errors_tests.blood)
  verifies that the generated APIs retain modeled wire names.
- [Validation tests](../../sdk/aws/validation_tests.blood) cover selected
  cross-field contracts, including XML namespaces and S3 range arithmetic.
  [DynamoDB models](../../sdk/codegen/dynamodb_model_tests.blood) check
  partial batches, token stability, transaction outcomes and clock samples.
  [S3 transfer models](../../sdk/aws/s3transfer/) exercise pinned downloads,
  multipart cleanup, cancellation and uncertain completion.
- The [consumer test](../../tests/install-generated.sh) builds a fresh Git
  consumer with the runtime, credential chain, curl transport and three service packages.
  A second package resolves a session through the public role and cache
  layers using a scripted STS exchange without curl. The generator and model
  checker stay out of both consumer lockfiles.
- The [provider tests](../../sdk/providers/) check credential selection, cache
  expiry and failure, SSO renewal and endpoint isolation. A [rotation model](../../sdk/roles/rotation_model_tests.blood)
  tests twelve web identity histories through the generated STS client.
- The [HTTPS peer](../../sdk/transport/loopback.py) independently verifies
  signatures with synthetic credentials and observes reuse of one connection.
  The [benchmark](../benchmarks.md) exercises both signing paths on loopback.
  A [pool model](../../sdk/transport/pool_model_tests.blood) checks handle ownership.
- The [disposable fixture tests](../../sdk/live/disposable_tests.blood) use
  scripted replies to verify ownership and cleanup without touching AWS.

## Live AWS

The live results below predate the switch to libcurl signing in the probes.
The current signer was exercised offline with an independent HTTPS peer.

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
produce a mismatch.

The separate [conformance runner](../conformance.md) also passed
these three operations against the AWS SDK for Go v2 in us-west-1 after
the provider and transport migration. This comparison follows pagination
for up to 20 pages. Both probes and the Go reference client were built on
Boiler. Both comparisons used the same three read-only operations.

A separate S3 run used one tagged disposable bucket in us-west-1. It checked
CreateBucket, HeadBucket, GetBucketTagging, a conditional 32-byte PutObject,
a ranged GetObject, ListObjectsV2, conditional DeleteObject and DeleteBucket.
The Go SDK checked the full object bytes. The CLI independently confirmed
ownership, tags, an empty bucket before deletion and HTTP 404 afterwards.
An anonymous read of public NOAA data in us-east-1 also exercised HeadObject,
three pages of listings, a ranged read and a missing key.

The detailed [S3 header comparisons](interop.md) use synthetic credentials
and scripted replies. The live runs did not exercise the KMS configuration
or capture the entire HTTP exchange.
