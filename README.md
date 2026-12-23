<img src="assets/blood-aws.png" width="88" alt="">

# blood-aws

A typed AWS SDK for Blood. Version **0.1.0** supports **19 operations across 4 services**.

## Supported operations

| Service | Operations |
| --- | --- |
| [DynamoDB](aws/dynamodb) | GetItem, PutItem, UpdateItem, DeleteItem, Query, Scan, BatchWriteItem, TransactGetItems, TransactWriteItems |
| [EC2](aws/ec2) | DescribeInstances, RunInstances, TerminateInstances |
| [Lambda](aws/lambda) | Invoke, ListFunctions |
| [S3](aws/s3) | GetObject, PutObject, ListObjectsV2, DeleteObject, DeleteObjects |

See [client layers and pagination](#client-layers-and-pagination) for usage details.

## Backends

Choose one `aws.Transport` layer at the composition root. All service calls
stay the same. Backends never switch automatically.

| Backend | Use | What the application brings in |
| --- | --- | --- |
| [aws.curl](aws/curl) | Production-oriented HTTPS and SigV4 | libcurl with AWS SigV4 support, the small [C bridge](aws/curl/transport.c) and the shared live runtime |
| [aws.native](aws/native) | Experimental interoperability and performance work | Blood HTTP, TLS, cryptography and the shared live runtime. No SDK C sources or external TLS library |
| [aws.mock](aws/mock) | Deterministic tests | A scripted transport and request recorder. No credential lookup, clock, network or live runtime |

**Do not use the native backend in production.** Blood's TLS and cryptographic
implementations are pre-alpha and unaudited. Use synthetic or disposable test
credentials. The curl backend delegates signing and HTTPS to libcurl. The SDK
itself is new and has not had an independent security audit.

## Quick start

The workspace was tested on Linux x86-64 with Blood 0.0.19 (compiler
`1cb0c024`, store `84dcf744`) and Clang 18. The native package pins Blood HTTP
to a compatible source revision. Keep [package.lock](package.lock) with the
workspace. For the curl example and the full suite, install libcurl headers and
a library with [CURLOPT_AWS_SIGV4](https://curl.se/libcurl/c/CURLOPT_AWS_SIGV4.html)
support. The tested remote worker used libcurl 8.5. On Ubuntu the development
package is `libcurl4-openssl-dev`.

From the checkout root, run the offline example first.

```sh
blood pkg fetch
blood run mockdemo.main
```

It prints `Functions on first page: 0`. The live examples run the same
[application function](examples/common/sample.blood) with a real Lambda
ListFunctions request limited to one result. They print a count and never
invoke the functions they find.

```sh
# Use a shell with temporary AWS credentials and lambda:ListFunctions.
export AWS_REGION=us-west-2
blood run curldemo.main

# In a disposable test environment only
blood run nativedemo.main
```

If you use Blood Boiler, install the curl headers on the build worker and
populate its Blood package cache using `blood pkg fetch`. Run live tests with
the returned binaries on the credentialed client. Never put AWS secrets in
a project file or compiler arguments.

## Install in another project

The repository is a [Blood workspace](workspace.blood). Fetch packages from
the same Git commit using their individual paths. Use the URL of your clone
and a full commit SHA in place of the placeholders below. No public registry,
repository URL or published tag is assumed. A local Git checkout also works
with a `file:///absolute/path/to/blood-aws` URL and
`BLOOD_PKG_ALLOW_LOCAL=1` for local sibling resolution.

For a minimal Lambda application using curl, put these dependencies in
`package.blood` and run `blood pkg lock`. Commit the resulting lockfile.

```blood
Package {
    name: "consumer"
    entry: "consumer.main"
    deps: [
        Dep { name: "aws", source: .Git { url: "REPO_URL", rev: "COMMIT_SHA", path: "aws/core" } }
        Dep { name: "lambda", source: .Git { url: "REPO_URL", rev: "COMMIT_SHA", path: "aws/lambda" } }
        Dep { name: "aws.runtime", source: .Git { url: "REPO_URL", rev: "COMMIT_SHA", path: "aws/runtime" },
            caps: [.Env, .Clock, .Random, .Scheduler] }
        Dep { name: "aws.curl", source: .Git { url: "REPO_URL", rev: "COMMIT_SHA", path: "aws/curl" },
            caps: [.Env, .Clock, .Random, .Scheduler], allow_ffi: true }
    ]
}
```

Choose the client dependencies you need from `aws/s3`, `aws/dynamodb`,
`aws/ec2` and `aws/lambda`, using their directory names as package names.
S3 and EC2 pull in Blood XML. Add `caps: [.Clock, .Random]` to the DynamoDB
dependency when using its optional transaction retry layer.

- **Mock** uses `aws`, your clients and `aws.mock` from `aws/mock`. Omit the
  live runtime and both HTTP backends. The mock requires no capability grants.
- **Native** uses `aws`, your clients, `aws.runtime` and `aws.native` from
  `aws/native`. Grant `aws.native` the capabilities
  `[.Env, .Clock, .Fs, .Net, .Process, .Random, .Scheduler]`. Remove the curl
  dependency and FFI permission. Add the following grants to the root
  workspace, or to the root package if there is no workspace.

```blood
grants: [
    Grant { via: ["aws.native", "http"], caps: [.Clock, .Fs, .Net, .Process, .Random, .Scheduler] }
    Grant { via: ["aws.native", "http", "schedule"], caps: [.Clock] }
    Grant { via: ["aws.native", "http", "tls"], caps: [.Fs] }
    Grant { via: ["aws.native", "http", "tls.io"], caps: [.Fs, .Net] }
]
```

[The installation test](tests/install.sh) creates fresh consumers for all
three choices, resolves each dependency tree from a temporary Git tag and builds
each executable. Its generated manifests are complete working examples.

## Supply a backend at the root

This is a complete `main.blood` for the curl manifest. The application depends
only on the typed Lambda service. Keep the outer scope alive across calls so
connections and refreshed credentials can be reused.

```blood
namespace consumer

priv fn first_page() -> lambda.ListFunctionsOutput needs { lambda.Client } fails { aws.Error } {
    lambda.Client.list_functions(lambda.ListFunctionsInput { max_items: .Some(1) })?
}

pub fn main() fails { aws.Error } {
    provide { std.sys.Host, aws.curl.Raw } {
        let cfg = aws.runtime.from_env()?
        let env = aws.runtime.capture_credential_env()
        provide { aws.runtime.Settings.Fixed(cfg, env), aws.curl.Backend, lambda.Live() } {
            let page = first_page()?
            std.sys.Stdio.eprintln("Functions on first page: ${page.functions.len()}")
        }
    }
}
```

The backend selection is one provider in the inner `provide`. Change
`aws.curl.Backend` to `aws.native.Backend` for native. Blood separately requires
the root to authorize the curl extern service `aws.curl.Raw` and the manifest
to opt into FFI. Remove those curl-only permissions when switching away.
The [curl](examples/curl/main.blood) and [native](examples/native/main.blood)
roots also demonstrate explicit lower-level wiring for loopback tests.

For an offline test of the same `first_page`, only the scripted provider and
client layer are needed. The [mock example](examples/mock/main.blood) also
demonstrates binary responses and service errors.

```blood
test "empty function page" {
    provide { aws.mock.Backend([aws.mock.text(200, r#"{"Functions":[]}"#)]), lambda.Live() } {
        assert first_page()?.functions.is_empty()
        assert aws.mock.Recorder.requests()[0].method == "GET"
        assert aws.mock.Recorder.remaining() == 0
    }
}
```

The script consumes one `Result<aws.Response, aws.Error>` per logical call.
Unexpected calls fail with `aws.Error.Transport`. The recorder captures unsigned
requests including bodies, so use synthetic data. Tests of signing and
per-attempt retries use the real transports against loopback.

## Architecture

```mermaid
flowchart TD
    App["Application code"] --> Clients["Typed Blood services and protocol codecs"]
    Clients --> T["aws.Transport"]
    T --> Mock["aws.mock.Backend<br/>script and recorder"]
    T --> Runtime["aws.runtime<br/>endpoints, deadline, retry policy"]
    Runtime --> Credentials["aws.CredentialProvider<br/>environment or cached IMDSv2"]
    Runtime --> Attempt["aws.runtime.Attempt"]
    Attempt --> Curl["aws.curl.Signed<br/>pooled libcurl handles"]
    Attempt --> Native["aws.native.Signed<br/>Blood SigV4 and pooled HTTP reactor"]
    Curl --> AWS["Regional AWS endpoint"]
    Native --> AWS
```

[Core](aws/core) defines request and response types, endpoint validation, pure
encoding and signing helpers, backoff calculations and structured errors.
[Runtime](aws/runtime) resolves credentials and runs attempts. Service clients
own protocol serialization, response decoding, replay eligibility and response
limits. The only C file binds the variadic curl API and bounded callbacks.
It has no service routing, environment lookup, controller actions or business
logic. The native and mock executables use the normal Blood runtime, which
links system libc on Linux.

To add a service, register its regional endpoint and overrides, implement a
typed service and layer over `aws.Transport`, and add request, response,
pagination and retry cases. Leave application ownership, leases, resource
provisioning and reconciliation in consumers. See [source acknowledgements](THIRD-PARTY-NOTICES.md).

## Client layers and pagination

| Layer | Details |
| --- | --- |
| `dynamodb.Live()` | GetItem and PutItem with typed attributes, expressions, consistent reads and conditional writes |
| `dynamodb.ExtendedLive()` | All other DynamoDB operations. Inspect unprocessed batch writes even on success |
| `dynamodb.TransactionsLive()` | Wraps TransactWriteItems with a stable client token and preserves ordered cancellation reasons and returned items in `dynamodb.Canceled` |
| `ec2.Live()` | Query API, filters, XML responses and launch-template launches with optional networking overrides |
| `lambda.Live()` | Synchronous, asynchronous and dry-run invocations. Check `function_error` even on HTTP 200 |
| `s3.Live()` | Path-style addressing, binary data, strict byte ranges and per-object delete failures |

Page calls fetch one page. Pass `last_evaluated_key` to `exclusive_start_key`
for Query and Scan, `next_continuation_token` to `continuation_token` for S3,
`next_token` to the next EC2 input and `next_marker` to Lambda's `marker`.
Stop when the cursor is absent. An empty filtered DynamoDB page can still have
a continuation key. Query and Scan treat a missing or empty `LastEvaluatedKey`
as the end. Keep the same filters for every page.

```blood
priv fn count_functions() -> u64 needs { lambda.Client } fails { aws.Error } {
    let input = lambda.ListFunctionsInput {}
    let count: u64 = 0
    loop {
        let page = lambda.Client.list_functions(input)?
        count += page.functions.len()
        if page.next_marker.is_none() { return count }
        input.marker = page.next_marker
    }
}
```

## Configuration, credentials and failure handling

- Set `AWS_REGION` or `AWS_DEFAULT_REGION`. The resolver uses regional HTTPS
  origins in the standard AWS partition. Pass raw keys and query values.
  Use `aws.Config.default_for_region("us-west-2")` for explicit configuration.
- The default provider uses the captured `AWS_ACCESS_KEY_ID`,
  `AWS_SECRET_ACCESS_KEY` and optional `AWS_SESSION_TOKEN`. This covers Lambda
  execution-role credentials. Partial credentials fail closed. Environment
  values are a snapshot. Rebuild the scope when the environment rotates.
- Without environment credentials, the selected HTTP backend uses a separate,
  restricted IMDSv2 transport to get EC2 instance-profile credentials. The
  provider coalesces concurrent refreshes and stops using expired credentials.
  Set `AWS_EC2_METADATA_DISABLED=true` to disable it. There is no IMDSv1 fallback.
- Use `aws.runtime.StaticCredentials(creds)` or your own `aws.CredentialProvider`
  with `aws.runtime.Live(cfg)` and the chosen signed attempt layer. Shared
  profiles, SSO, ECS credential endpoints, web identity and STS AssumeRole
  are outside the built-in chain. The live test launcher can export an AWS CLI
  profile to temporary environment credentials.
- Trusted origin overrides are `AWS_ENDPOINT_URL_S3`,
  `AWS_ENDPOINT_URL_DYNAMODB`, `AWS_ENDPOINT_URL_EC2` and
  `AWS_ENDPOINT_URL_LAMBDA`. They receive signed traffic and session tokens.
  Paths, userinfo, queries and fragments are rejected. Cleartext HTTP is
  restricted to explicit loopback hosts, aside from the separate fixed
  metadata origin. The native default reactor blocks private IPs and HTTP.
  For tests use the example's explicit reactor configuration and dummy keys.
  Both transports disable redirects.
- `timeout_ms` defaults to 30,000 per call across attempts and backoff.
  Credential retrieval has separate bounded metadata timeouts. A blocking
  credential provider can overrun the call budget. The runtime rechecks
  cancellation and the deadline after resolution, before handing the request
  to the signing backend. Increase the timeout for
  long synchronous invocations. Responses are buffered with byte limits.
  Full S3 reads default to 64 MiB. Use a range or set `max_response_bytes`.
- `max_attempts` defaults to three including the first. Safe calls retry
  transient transport failures and HTTP 408, 429, 500, 502, 503 and 504 with
  bounded full jitter and numeric Retry-After. Each attempt resolves credentials
  and signs afresh. RunInstances is replayable only with a nonempty client
  token. Ordinary Invoke, S3 writes and ordinary DynamoDB writes are never
  automatically replayed by the transport. Reconcile ambiguous writes before
  issuing another one. The DynamoDB Transactions layer retries recognized
  transient 4xx refusals with the same token and payload. A 5xx leaves the
  write outcome unknown even when the response body names a retryable error.
- Handle `aws.Error.Config`, `Credentials`, `Transport`, `InvalidResponse` and
  `Service { status, code, message }` separately. Avoid logging credentials,
  signed headers, payloads or untrusted service messages.

The initial release covers the operations above. It omits streaming request
signatures, multipart transfers, SigV4a, specialized endpoint variants and
automatic cross-region redirects.

## Verification

| Command | Coverage |
| --- | --- |
| `blood test` | Offline unit, property, protocol, model and mock conformance tests |
| `make models` | Run just the eight exhaustive model tests |
| `blood check` and `blood lint aws/ examples/` | Workspace type checks and SDK lint |
| `make loopback` | Build all three examples, run mock, verify live transport signatures, bytes, retries, redirects, limits and socket reuse on loopback |
| `make interop` | Regenerate all 39 [AWS SDK for Go v2 fixtures](aws/interop) in a temporary directory and compare byte-for-byte |
| `make install-test` | Build fresh Git consumers and check Linux dynamic linkage |
| `make bench` | Alternate five rounds of 500 signed, sequential ListFunctions calls per backend after ten warmups per round |
| `make verify` | All offline checks above except timing, after dependencies have been fetched |

The harnesses use Python 3, Make and Git. Fixture regeneration also uses the
Go toolchain specified by [go.mod](aws/interop/go.mod). Ordinary Blood tests
use the committed fixtures and need no Go compiler. The benchmark measures a
warm HTTP/1.1 loopback connection, signing, JSON decoding and a Python peer.
It excludes TLS handshakes, internet latency and AWS processing. Treat it as a
local regression benchmark.

### Model verification

Blood's `verify` package is a test-only dependency. Run `blood test -k 'model:'`
to explore every reachable state in the finite models below. Each test uses
the asserting verifier API, so hitting an exploration limit fails the test.
Reachability assertions check that the scenarios of interest actually occur.
The models use synthetic data and require no AWS access.

| Model | Scope and checks |
| --- | --- |
| [IMDSv2 cache](aws/runtime/credentials_model_tests.blood) | Two callers and two refresh generations. Compare the real cache and wait flags with the model across refresh, expiry, failure, cancellation and delayed wakeups. Progress assumes metadata calls finish and signalled waiters run. |
| [Request lifecycle](aws/runtime/retry_model_tests.blood) | One to three attempts. Replay terminal histories through the retry loop with a scripted clock, rotating credentials, cancellation and transport faults. Check the shared deadline, backoff and dispatch counts. |
| [Write idempotency](aws/runtime/idempotency_model_tests.blood) | Drive seven operation variants across all four clients. Drop replies, simulate outages or reject requests and check which writes replay and whether the token and payload survive. |
| [DynamoDB transactions](aws/dynamodb/transaction_model_tests.blood) | Explore up to seven attempts with generated and supplied tokens. Check cancellation reason order, retry limits and ambiguous outcomes. |
| [curl pool](aws/curl/pool_model_tests.blood) | Interleave two borrowers with up to seven earlier leases returning. Check exclusive ownership, overflow at eight idle handles and eventual shutdown. Handle IDs abstract FFI allocation and release. |
| [Native streams](aws/native/stream_model_tests.blood) | Replay reads through the production response reader with a two-byte cap, empty reads, stalls, errors, cancellation and timeout. Check eventual closure and exactly one close per opened body. |
| [DynamoDB pages](aws/dynamodb/pagination_model_tests.blood) and [string cursors](aws/runtime/pagination_model_tests.blood) | Follow up to three pages. Check Query and Scan keys across filtered pages, plus S3, EC2 and Lambda token forwarding, immediate repeats and failures. The caller owns the loop. |

These proofs cover the stated bounds and assumptions. The request models
treat signing and sending as one backend operation. The fixture and loopback
tests exercise the actual wire format, signing and transport behavior.

### Benchmark results

One Linux x86-64 Blood Boiler run with libcurl 8.5 measured the following
times in microseconds per call. The median is taken over the five round
averages. The harness alternates the backend order between rounds.

| Backend | Round 1 | Round 2 | Round 3 | Round 4 | Round 5 | Median |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| curl | 106.38 | 106.47 | 107.69 | 105.87 | 106.79 | 106.47 |
| native | 81.50 | 82.05 | 81.18 | 81.51 | 81.07 | 81.50 |

### Opt-in real AWS checks

Build first with `make build`. Use a temporary role with
`lambda:ListFunctions` and `ec2:DescribeInstances`. Supply an existing bucket
and table to also test `s3:ListBucket` and `dynamodb:Scan`. The launcher ignores
endpoint overrides, disables IMDS and requires a session token. Omit
`--profile` to use temporary credentials already exported in the shell.

```sh
python3 tests/live.py --profile PROFILE --region us-west-2 \
    --bucket EXISTING_BUCKET --table EXISTING_TABLE
```

The [launcher](tests/live.py) performs reads only, including a count-only scan
limited to one evaluated item. Requests may incur AWS charges. It defaults to
curl. Only use `--experimental-native` with disposable credentials in a test
account. The live checks are excluded from every automatic test target.

## License

Blood AWS is available under the [MIT License](LICENSE). See the
[third-party notices](THIRD-PARTY-NOTICES.md) for attribution.
