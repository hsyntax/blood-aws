# Protocol generator evaluation

The [upstream workspace](../../vendor/guizmaii/) is a frozen comparison
point. Its packages have the same names as several SDK packages. Keep them
outside the production workspace. The audit builds a temporary third
workspace so the two generators can be evaluated independently.

## Run on Blood Boiler

Use Bash, Git, GNU sed, patch and the Boiler shim for Blood 0.0.23.
From the root of the repository run

```sh
make audit-generator
```

The driver stages files locally and sets `BOILER_REMOTE=always` for the
shim. The worker resolves the test-only `verify` package from the SDK
generator's lockfile. It runs the original suite with the overlays, type
checks, lints and builds the generator. All generation and client checks run
inside the inventory test on the worker. The nested compiler uses a separate
store so it cannot silently check the parent workspace. No SDK credentials,
live requests, CRT or AWS CLI model downloads are involved.

Use a selector to run a subset. The inventory test prints the child suite
summary with `--show-output`.

```sh
audit/guizmaii/run.sh codegen/inventory_tests.blood --show-output
audit/guizmaii/run.sh codegen/planner_tests.blood --seeds 73603:100
audit/guizmaii/run.sh aws/lifecycle_tests.blood
```

## Evidence and interpretation

- [Inventory](codegen/inventory_tests.blood) hashes each of the eleven
  [locked models](../../models/models.lock) and checks every operation
  shape, including those attached through resources. The current models
  each contain one service. A skip, missing or extra operation, wrong
  protocol, duplicate method or change between two renders fails the test.
  Upload and stream helpers must follow their original operation. All
  1,475 operations are generated into a clean workspace and checked together.
- Five clients have matching upstream fixtures. DynamoDB, Lambda, S3 and STS
  match byte for byte. For EC2 the [model delta](ec2-pin.patch) adds 46
  instance type constants to the staged fixture before comparison. Refresh
  this delta on a pin change only after reviewing the generated differences.
- The [endpoint test](conformance/endpoint_tests.blood) runs 1,309 cases on
  the model rules and again on the fresh packages, exercises 411 modeled
  operation inputs and checks endpoint reachability for all 1,475 operations.
  The tests use the upstream rules engine and AWS's expected results.
- [Twelve Go SDK comparisons](interop.md) cover a sample of all six protocols
  in our models. [The 29 Smithy REST cases](rest.md) exercise wire behavior
  separately. Neither set establishes complete protocol compliance.
- [The planner models and properties](planner.md) check input bindings,
  exact protocol identity, identifier collisions and deterministic rendering.
  The [protocol patch](protocol-ids.patch) prevents foreign traits from
  selecting an AWS backend and corrects the namespace of an upstream CBOR
  test fixture. It applies only during the audit.

## Adoption decision

Keep the SDK's current generator until the following gaps have explicit
handling. The isolation means running this suite cannot enable new SDK
operations or change retry behavior.

1. **Replay safety.** [The retry test](aws/lifecycle_tests.blood) shows
   that the optional standard retry layer resends a buffered PutItem after
   an ambiguous timeout or HTTP 503 when more than one attempt is allowed.
   Our [operation policy](../../codegen/replay.blood) forbids that replay.
   Preserve this policy at the call boundary and default unreviewed writes
   to a single attempt.
2. **Pagination.** The same file explores all 256 four-response traces over
   absent, empty, A and B string tokens. The upstream helper terminates on
   254. A/B/A/B and B/A/B/A can repeat indefinitely. Require a bounded page
   count or cycle detection before exposing an automatic drain loop.
3. **REST XML.** Two diagnostic tests reproduce a skipped operation for an
   attribute on a synthesized document root and a rejected service for a
   nested list. A passing diagnostic records the limitation. The other tests
   do not count it as supported.
4. **Runtime integration.** The [existing upstream tests](../../vendor/guizmaii/codegen/generated_pages_tests.blood)
   exercise selected waiters, and [retry tests](../../vendor/guizmaii/aws/retry_tests.blood)
   cover response streams and one-shot uploads. The audit has no live
   transport, authenticated AWS results or exhaustive stream coverage.
   Before adoption, connect a client to our transport and run the
   [restricted live scenarios](../../docs/conformance.md) against that client.
