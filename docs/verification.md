[blood-aws](../README.md)

# Verification

Run these checks from the SDK checkout after `blood pkg fetch`.

| Command | Coverage |
| --- | --- |
| `blood test` | Offline unit, property, protocol, model and mock conformance tests |
| `make models` | Run just the eleven exhaustive model tests |
| `make check-generated` | [Reproducibility, drift detection and generator tests](codegen.md) |
| `make check` | Workspace type checks and SDK lint |
| `make loopback` | Check mock behavior and verify live transport signatures, bytes, retries, redirects, limits and socket reuse on loopback |
| `make interop` | Regenerate all 41 [AWS SDK for Go v2 fixtures](../aws/interop) in a temporary directory and compare byte-for-byte |
| `make install-test` | Build fresh Git consumers and check Linux dynamic linkage |
| `make bench` | Alternate five rounds of 500 signed, sequential ListFunctions calls per backend after ten warmups per round |
| `make verify` | All offline checks above except timing, after dependencies have been fetched |

The harnesses use Python 3, Make and Git. Fixture regeneration also uses the
Go toolchain specified by [go.mod](../aws/interop/go.mod). Ordinary Blood tests
use the committed fixtures and need no Go compiler. See the [benchmark guide](benchmarks.md) for timing details.

## Model verification

Blood's `verify` package is a test-only dependency. Run `blood test -k 'model:'`
to explore every reachable state in the finite models below. Each test uses
the asserting verifier API, so hitting an exploration limit fails the test.
Reachability assertions check that the scenarios of interest actually occur.
The models use synthetic data and require no AWS access.

| Model | Scope and checks |
| --- | --- |
| [ECS and IMDSv2 cache](../aws/runtime/credentials_model_tests.blood) | Two callers and two refresh generations. Compare the real cache and wait flags with the model across refresh, expiry, failure, cancellation and delayed wakeups. Progress assumes metadata calls finish and signalled waiters run. |
| [Request lifecycle](../aws/runtime/retry_model_tests.blood) | One to three attempts. Replay terminal histories through the retry loop with a scripted clock, rotating credentials, cancellation and transport faults. Check the shared deadline, backoff and dispatch counts. |
| [Write idempotency](../aws/runtime/idempotency_model_tests.blood) | Drive seven operation variants across all four clients. Drop replies, simulate outages or reject requests and check which writes replay and whether the token and payload survive. |
| [DynamoDB transactions](../aws/dynamodb/transaction_model_tests.blood) | Explore up to seven attempts with generated and supplied tokens. Check cancellation reason order, retry limits and ambiguous outcomes. |
| [Batch processing](../aws/dynamodb/batch_model_tests.blood) | Explore partial reads and writes over three attempts, checking that retries include only outstanding work. |
| [Paired S3 cursors](../aws/s3/cursor_model_tests.blood) | Follow version and multipart upload listings up to three pages, including repeated and malformed markers. |
| [Multipart transfers](../aws/s3/transfers_tests.blood) | Replay two-part uploads with create, part, abort and completion failures. Check request order, exact bytes, cleanup and unconfirmed outcomes. |
| [curl pool](../aws/curl/pool_model_tests.blood) | Interleave two borrowers with up to seven earlier leases returning. Check exclusive ownership, overflow at eight idle handles and eventual shutdown. Handle IDs abstract FFI allocation and release. |
| [Native streams](../aws/native/stream_model_tests.blood) | Replay reads through the production response reader with a two-byte cap, empty reads, stalls, errors, cancellation and timeout. Check eventual closure and exactly one close per opened body. |
| [DynamoDB pages](../aws/dynamodb/pagination_model_tests.blood) and [string cursors](../aws/runtime/pagination_model_tests.blood) | Follow up to three pages. Check Query and Scan keys across filtered pages, plus S3, EC2 and Lambda token forwarding, immediate repeats and failures. The caller owns the loop. |

These proofs cover the stated bounds and assumptions. The request models
treat signing and sending as one backend operation. The fixture and loopback
tests exercise the actual wire format, signing and transport behavior.

## Opt-in real AWS checks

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
