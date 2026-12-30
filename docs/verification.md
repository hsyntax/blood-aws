[blood-aws](../README.md)

# Verification

Use [Blood 0.0.27](https://github.com/anomalyco/blood/releases/tag/v0.0.27)
with the sealed standard library from the same archive. Check `blood --version`,
then run `blood pkg fetch` from the SDK checkout and again in `codegen/`.
The SDK and generator lockfiles pin the same test-only `verify` package.
The SDK also pins `http`, `regex`, `tls` and `xml` to v0.0.27. CI verifies the Linux x86-64
release archive against a pinned SHA-256 digest before extraction.

| Command | Coverage |
| --- | --- |
| `make test` | Simulate disposable AWS setup and cleanup offline, then run `blood test` |
| `make conformance-check` | Validate the operation registry and exercise launcher failure paths offline |
| `make conformance-build` | Build curl, experimental native and Go reference clients without accessing AWS |
| `blood test` | Offline unit, property, protocol, model and mock conformance tests |
| `make properties` | Run seeded properties in both the SDK and generator workspaces |
| `make models` | Explore the bounded SDK and generator models |
| `make parity` | [Compare migrated bindings](codegen.md#protocol-compatibility) with their original wire contract and run AWS SDK for Go fixture tests |
| `make check-generated` | [Reproducibility, drift detection and generator tests](codegen.md) |
| `make check` | Workspace type checks and SDK lint |
| `make loopback` | Check mock behavior and verify live transport signatures, bytes, retries, redirects, limits and socket reuse on loopback |
| `make interop` | Regenerate the [AWS SDK for Go v2 fixtures](../aws/interop) in a temporary directory and compare byte-for-byte |
| `make install-test` | Install the checkout by Git revision and exercise the new consumer APIs |
| `make install-release-test` | Install the current release tag from GitHub in fresh consumers |
| `make bench` | Alternate five rounds of 500 signed, sequential ListFunctions calls per backend after ten warmups per round |
| `make verify` | Run the offline suites with ordinary test defaults, plus generation, lint, fixture, loopback and install checks |

The harnesses use Python 3, Make and Git. Fixture regeneration also uses the
Go toolchain specified by [go.mod](../aws/interop/go.mod). Ordinary Blood tests
use the committed fixtures and need no Go compiler. See the [benchmark guide](benchmarks.md) for timing details.

The [loopback peer](../tests/loopback.py) checks ingress reads and changes,
text secret creation, retrieval and deletion, a binary KMS request and an
SES v1 submission. A simulated SES 503 must result in a single send. All
keys, messages, recipients and credentials are synthetic.

The harness runs each live backend with a synthetic SSO profile in a temporary
home directory and no AWS CLI in its search path. It checks that missing and
expired logins produce actionable errors without exposing tokens. The
[credential integration tests](../aws/runtime/bootstrap_tests.blood) use a
scripted HTTP attempt to check successful login reuse, OIDC renewal and Lambda
signing across distinct application and SSO regions.

The peer also exercises both STS providers
on each backend. It verifies the source signature, checks that web identity
sends no AWS signing headers, and validates two signed requests per returned
session. All six exchanges must share one connection.

## Escaped Lambda paths

The peer checks the request target and signature independently. A slash
inside a runtime ARN travels as `%2F` and enters the canonical path as
`%252F`. The function policy case also checks that query escapes keep their
original encoding.

The [curl backend](../aws/curl/client.blood) checks the linked library at
runtime. For versions before [curl’s 8.14.0 signing update](https://github.com/curl/curl/pull/17129),
it supplies the escaped Lambda path separately to the signer and sends the
original target using `CURLOPT_REQUEST_TARGET`. Both paths use libcurl for
SigV4. The loopback test covers the installed library without AWS credentials.

## Conditional S3 copy

After `make loopback`, run `python3 tests/loopback.py --conditional-copy`
to check the libcurl loaded by the example and the native signer with synthetic
credentials. The peer verifies the signature and requires both the source and
its ETag condition in the signed headers. The test uses no AWS resources.

On Linux we observed libcurl 8.5.0 sorting `x-amz-copy-source-if-match`
before `x-amz-copy-source`. AWS rejected the request with
`SignatureDoesNotMatch`. This affects conditional CopyObject and UploadPartCopy.
Use a newer build that passes this check, such as the tested 8.21.0.
Keep the precondition to protect against copying a changed object.

## Continuous integration

On pull requests, merge groups and pushes to `main`, the [SDK workflow](../.github/workflows/models.yml)
runs four jobs in parallel on isolated GitHub-hosted runners. All four must pass
for the required **Blood model verification** check to succeed.

| Job | Checks |
| --- | --- |
| SDK | Release verification logic, `make test` and `make check` |
| Generator and loopback | `make check-generated` and `make loopback` |
| Conformance | `make conformance-build` and the Go reference client tests. Go modules and build outputs are cached using the toolchain and module files. |
| Install | `make install-test` from a fresh local Git repository |

The full SDK suite includes the protocol parity and runtime model tests.
The generator suite includes the Smithy models. Use `make parity` and
`make models` for focused runs locally.

## Consumer installation

All installation targets build separate mock, curl and native consumers on
Linux. They run the mock executable, check that only curl links libcurl and
inspect each lockfile for unwanted backends and test dependencies. The
checkout test uses a temporary Git repository with a local file URL.
Its consumers build locally because a remote Boiler worker cannot fetch that
repository. The release test can build remotely. The checkout test runs
[external consumer tests](../tests/consumer_tests.blood) against
the mock backend. They check the DynamoDB clock sample, the EC2 primary
interface deletion flag, Lambda reads and control plane clients, including
all three SSM calls, without contacting AWS.
An [additional consumer](../tests/roles_consumer_tests.blood) exercises signed
AssumeRole and file-based web identity through a scripted attempt layer,
without installing a network backend.

The [release workflow](../.github/workflows/release.yml) always installs fresh
consumers from the public tag. After installation it looks for a successful
SDK workflow on the exact tagged commit. A PR run qualifies only if the
tagged commit already contained the tested base, so the merge introduced no
additional changes. Without a matching result, including when the lookup
fails or verification is still pending, it runs all four jobs.
To reproduce the installation locally, check out the release tag and run
`make install-release-test`.

## Property tests

Run from the repository root after fetching the locked packages.

```sh
make properties                          # 32 seeds per property, starting at zero
make properties SEED=100 TRIALS=10       # seeds 100 through 109
make properties SEED=107 TRIALS=1        # replay one seed in both workspaces
blood test -k 'property: Invoke' --seed 107
(cd codegen && blood test -k 'property: Query generation' --seed 107)
```

The target selects `property:` names and uses Blood's `--seeds START:COUNT`.
Each `(seed: u64)` test runs once per seed. The `--trials` flag alone leaves
these tests at Blood's default eight seeds. Check the reported `cases=`
value and look for skipped tests. A seed may generate several related cases.
The endpoint and signing tests retain their original fixed corpora at seed zero.

The [nightly job](../.github/workflows/models.yml) runs
`make properties SEED=0 TRIALS=512` at 04:23 UTC on the default branch.
It shares the [pinned compiler setup](../.github/actions/setup-blood/action.yml)
with the regular verification jobs. CI uses synthetic inputs without AWS
credentials or access to Blood Boiler.
Pull requests still run the ordinary SDK and generator suites, including
their default property cases.

To reproduce a failure, save the commit, compiler revision, workspace, test
name and failing seed. Use the matching workspace and a distinctive name
substring with `--seed` as above. If Blood prints a replay token, pass it
to the same test with `--replay TOKEN` in place of `--seed`. Preserve the
smallest failing input as a regression test before fixing the implementation.

The properties cover generated Query, EC2 Query, REST JSON, REST XML and AWS
JSON requests and responses. They exercise encoding, omitted and explicit
options, malformed documents, unknown fields, required members, and cursor
progress across empty pages. Runtime properties probe credential refresh and
expiry, provider failures, HTTP dates and clock freshness. Generator properties
vary member order, projected fields, target types and unsupported traits.

## Adding an operation

1. Include a small usage example and focused unit tests for success, validation,
   modeled and unknown service errors, and malformed success responses.
2. Add a `property:` test taking `(seed: u64)`. Use `std.tape.fresh(seed)`
   for bounded inputs and compare with independent expected bytes or values.
   Exercise defaults, boundaries and invalid mutations. Include empty pages,
   opaque cursor forwarding, repeat rejection and termination for listings.
3. Update the replay oracle. Add or extend a bounded `verify` model for
   security-sensitive bindings, state transitions, replay or resource ownership.
   Exercise production paths, compare against an independent expectation,
   assert reachability and document the bounds and assumptions below.
4. Record an independent AWS SDK wire fixture using a fake HTTP endpoint,
   commit the fixture and compare the client against it in `make parity`.
   See [protocol compatibility](codegen.md#protocol-compatibility) for migration
   checks. Regenerate through the emitter and run `make check-generated`.
5. Keep live integration [explicitly opt-in](#opt-in-real-aws-checks).
   Document any permissions, resources and costs. Keep ordinary tests and
   CI offline with respect to AWS.

## Model verification

Run `make models` to explore every reachable state in the finite models below.
Use `blood test -k 'model:'` in either workspace to run just its models. Each test uses
the asserting verifier API, so hitting an exploration limit fails the test.
Reachability assertions check that the scenarios of interest actually occur.
The models use synthetic data and require no AWS access.

The [CI suites](#continuous-integration) run the models as part of the full
test suites. Run `make models` as usual with Blood Boiler.
To require a remote worker for this check, use `BOILER_REMOTE=always make models`.

### Generator and control plane

| Model | Scope and checks |
| --- | --- |
| [Smithy projections](../codegen/projection_model_tests.blood) | 432 CreateSecret and 648 GenerateMac variants combine member order, extra fields, authentication, operation selection, sensitivity, bounds and token or enum changes. Four variants per operation must emit identical code. All others must fail generation. |
| [SSM projections](../codegen/ssm_projection_model_tests.blood) | Explore 120 variants per operation. Four preserve output. Reject changes to required fields, authentication, value sensitivity, enum values, defaults, target bindings and bounds. |
| [Identity Center projections](../codegen/sso_projection_model_tests.blood) | Exercise 432 variants each for GetRoleCredentials and CreateToken. Four preserve identical output. Reject changes to required inputs, authentication, routes, sensitive bindings and expiration types. |
| [Secret version projections](../codegen/secret_versions_model_tests.blood) | Check 195 DescribeSecret, PutSecretValue and GetSecretValue variants. Six retain identical output. Reject changes to version maps, stage lists, selectors, tokens, sensitivity and metadata types. |
| [Secret creation](../aws/secretsmanager/create_model_tests.blood) | Cross name and Unicode value length boundaries with token lengths and entropy availability. Check 172 preflight refusals without dispatch and 80 responses with matching or mismatched names and versions. |
| [Concurrent first use](../aws/secretsmanager/first_use_model_tests.blood) | Replay 180 histories of two callers over 2–5 logical calls. Successful callers must agree on the stored secret and version. Include conflicting creates, stale reads, denials and lost replies before or after commit. |
| [EC2 inventory projections](../codegen/ec2_inventory_model_tests.blood) | Explore 360 DescribeVpcs variants combining wire renames, extra inputs, page bounds, nested XML and pagination metadata. Check the four compatible outputs and require rejection of the other 356. |
| [Ingress reads](../aws/ec2/ingress_model_tests.blood) | Cross 65 ordered subsets of four source families with 21 protocol and port cases. Damage the first source in six ways per nonempty ordering. Verify that valid siblings cannot hide a malformed source. |
| [Ingress changes](../aws/ec2/ingress_model_tests.blood) | Exercise 31 acknowledgement histories for each write, six unmatched-set variants for revoke, and transport loss and HTTP 503 for each operation. Require exactly one direct positive acknowledgement. |
| [Error redaction](../aws/runtime/response_model_tests.blood) | Test 224 service errors across five sensitive inputs, including SSM values. Vary fragment position, identifier collisions, malformed and future codes, and header, JSON or XML origin. Compare the complete public error. |
| [SES result scope](../aws/runtime/response_model_tests.blood) | Explore 625 XML responses with five result envelopes and three sibling positions. Only 24 have a single direct, nonempty text ID in the correct scope. |
| [KMS response integrity](../aws/runtime/response_model_tests.blood) | Check 300 combinations of requested and returned algorithms, MAC encoding and size, and key fields. Four valid responses must decode to the expected bytes. |

The first-use model exercises a test adapter for the [documented caller workflow](services/secretsmanager.md).
It starts with an absent secret, assumes atomic creation without deletion or
rotation, and allows one read after a conflict. A stale read can cause an
explicit failure. The redaction cases cover exact plaintext and base64
fragments in service errors. The KMS cases check wire decoding only.

### Runtime and other services

| Model | Scope and checks |
| --- | --- |
| [Disposable S3 cleanup](../examples/mock/disposable_tests.blood) | Replay eleven histories through the real cleanup probe. Refuse foreign, versioned and unpinned objects, check conditional deletion and require confirmation after success. |
| [Credential selection](../aws/runtime/credentials_selection_model_tests.blood) | Two lookups in each of 4,602 histories across 1,950 combinations of environment credentials, profile, config path, ECS settings and IMDS availability. Check precedence, login failures, recovery and cache hits. A selected SSO profile must never fall through to metadata. |
| [STS, SSO, ECS and IMDSv2 cache](../aws/runtime/credentials_model_tests.blood) | Two callers and two refresh generations. Compare the real cache and wait flags with the model across role changes, refresh, expiry, failure, cancellation and delayed wakeups. Progress assumes source calls finish and signalled waiters run. |
| [SSO lifecycle](../aws/runtime/sso_lifecycle_model_tests.blood) | Compare the provider, generated calls and token file against 130 states and 201 transitions. Probe before refresh, at refresh and at hard expiry. Recovery assumes another lookup with a usable login and working endpoints. |
| [SSO renewal](../aws/runtime/sso_renewal_model_tests.blood) | Replay 72 schedules with two file handles, a controlled clock and an in-memory filesystem. Vary the first writer's outcome, lock release, timing and CLI changes before publication. Check bounded waiting, reuse, lock release and stale write rejection. |
| [OIDC errors](../aws/runtime/sso_errors_model_tests.blood) | Check 70 combinations of error and wire location through both the generated client and credential provider. Distinguish throttling from login failures, redact reflected input and preserve the token file. |
| [Credential dispatch](../aws/runtime/credential_isolation_model_tests.blood) | Cross nine operations, five destinations, two transport scopes and request mutations. Of 960 cases, two require signing, ten skip it and 948 must fail before lookup or dispatch. |
| [STS XML credential scope](../aws/sts/xml_model_tests.blood) | For each role operation, explore all 64 three-element sequences of direct tokens, foreign namespace tokens, nested extensions and empty elements that rebind a prefix. Accept exactly one direct token in the root namespace. |
| [Web identity rotation](../aws/roles/rotation_model_tests.blood) | Twelve histories at cache hit, refresh and expiration. Exercise rotated and missing files, STS denial, an expired response and recovery with a fresh token. |
| [Request lifecycle](../aws/runtime/retry_model_tests.blood) | One to three attempts. Replay terminal histories through the retry loop with a scripted clock, rotating credentials, cancellation and transport faults. Check the shared deadline, backoff and dispatch counts. |
| [Replay safety](../aws/runtime/idempotency_model_tests.blood) | Explore up to three attempts per operation, including all three invocation modes. Check lost replies, 503s, denials, send counts and identical retry bytes. The STS and Identity Center credential exchanges send at most once. Web identity, SSO and OIDC must skip AWS credential lookup. RunInstances varies omitted, false and true DeleteOnTermination, checks primary DeviceIndex and only replays with a token. |
| [DynamoDB table projections](../codegen/dynamodb_tables_model_tests.blood) | Vary token targets, pagination traits, page limits, list elements and key schema bindings. Check that compatible extensions preserve generated code and incompatible changes fail generation. |
| [DynamoDB clock](../aws/runtime/clock_model_tests.blood) | Replay every pair of probes through the runtime. Accept 60 seconds and reject one nanosecond over, including both attempts and backoff. Missing or invalid dates, service errors and transport failures must never return a previous sample. |
| [DynamoDB transactions](../aws/dynamodb/transaction_model_tests.blood) | Explore up to seven attempts with generated and supplied tokens. Check cancellation reason order, retry limits and ambiguous outcomes. |
| [Batch processing](../aws/dynamodb/batch_model_tests.blood) | Explore partial reads and writes over three attempts, checking that retries include only outstanding work. |
| [Paired S3 cursors](../aws/s3/cursor_model_tests.blood) | Follow version and multipart upload listings up to three pages, including repeated and malformed markers. |
| [ListParts](../aws/s3/parts_model_tests.blood) | Check XML decoding, query parameters and the lazy helper over up to five pages. Require numeric progress through 1, 9, 10 and 10,000. Reject missing, malformed, repeated and decreasing markers. |
| [Multipart uploads](../aws/s3/transfers_tests.blood) | Probe 32 public size boundaries through the first effect, including the 10,000-part limit. Replay 96 two- and three-part histories with scaled spans. Check reads, bytes, receipts, abort failures and ambiguous completion. |
| [Ranged downloads](../aws/s3/download_model_tests.blood) | Zero to five bytes with one- to three-byte chunks. Check ETag and version pins, same-size replacements, malformed ranges, failed GETs and refused writes. Only validated, contiguous bytes may reach the sink. |
| [Transfer cancellation](../aws/s3/cancellation_model_tests.blood) | Cancel a native task scope before work and at each effect boundary of a single PUT, a two-part upload and a two-range download. Check the exact effect sequence, best-effort abort, retained upload ID and late cancellation after success. |
| [curl pool](../aws/curl/pool_model_tests.blood) | Interleave two borrowers with up to seven earlier leases returning. Check exclusive ownership, overflow at eight idle handles and eventual shutdown. Handle IDs abstract FFI allocation and release. |
| [Native streams](../aws/native/stream_model_tests.blood) | Replay reads through the production response reader with a two-byte cap, empty reads, stalls, errors, cancellation and timeout. Check eventual closure and exactly one close per opened body. |
| [DynamoDB pages](../aws/dynamodb/pagination_model_tests.blood) and [string cursors](../aws/runtime/pagination_model_tests.blood) | Follow up to three pages. Check Query and Scan keys across filtered pages, plus S3, EC2 and Lambda token forwarding, immediate repeats and failures. The caller owns the loop. |

These proofs cover the stated bounds and assumptions. The download model
assumes S3 honors version and If-Match conditions. A sink may have performed
a partial write when it returns an error. The transfer models observe logical
requests, while the replay model checks individual backend attempts.
The request models treat signing and sending as one backend operation.
The fixture and loopback tests exercise the actual wire format, signing
and transport behavior.

## Opt-in real AWS checks

Use the [operation registry and conformance runner](conformance.md) for
per-operation reports, comparisons with the AWS SDK for Go and instructions
for the restricted Warp Tech profile.

Run `make build`, then use `python3 tests/live.py --help` for the available
options. Use a temporary role with `lambda:ListFunctions` and
`ec2:DescribeInstances`. Supply an existing bucket and table to also test
`s3:ListBucket` and `dynamodb:Scan`. The launcher ignores endpoint overrides,
disables IMDS and requires a session token. Omit `--profile` to use temporary
credentials already exported in the shell.

The [launcher](../tests/live.py) calls STS GetCallerIdentity without printing
identity fields. It performs reads only, including a count-only scan limited
to one evaluated item. Requests may incur AWS charges. It defaults to
curl. Only use `--experimental-native` with disposable credentials in a test
account. The live checks are excluded from every automatic test target.

For opt-in **write** checks, follow the [disposable S3 and DynamoDB
guide](integration.md). The separate launcher creates and removes tagged
resources in a test account. It requires temporary credentials, an expected
account ID and explicit permission to create resources.
