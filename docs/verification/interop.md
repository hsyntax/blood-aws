# Generated clients against the Go SDK

Run `make check-generated` from the repository root.
The tests read the [checked-in Go v2 recordings](../../tests/interop/fixtures)
directly. Each call goes through the freshly generated service's `Live` implementation,
`aws.Call.Live` and endpoint resolution. A pass-through signer and an in-memory
transport capture one request and replay the recorded response. The tests use
synthetic inputs and need no credentials.

| Service | Operations | Recordings | Covered examples |
| --- | ---: | ---: | --- |
| DynamoDB | 10 | 13 | Item reads and writes, conditional errors, partial batches, cursors and transaction cancellation reasons |
| EC2 | 12 | 14 | Launches with explicit and automatic tokens, termination, network inventory and security group rules |
| Lambda | 42 | 43 | Durable executions, capacity providers, code signing, function configuration, binary Invoke and throttling |
| S3 | 6 | 14 | PutObject, HeadObject, GetObject, DeleteObject, DeleteObjects and ListObjectsV2 |
| KMS | 1 | 1 | GenerateMac with binary input and output |
| Secrets Manager | 5 | 6 | CreateSecret, GetSecretValue with and without a version, PutSecretValue, DescribeSecret and DeleteSecret |
| SES | 1 | 1 | SendEmail with multiple destinations and escaped form fields |
| SSM | 3 | 3 | GetParameter, GetParameters with missing names and PutParameter |
| STS | 2 | 4 | AssumeRole and AssumeRoleWithWebIdentity, including service errors |

The [inventory audit](../../tests/generated/inventory_tests.blood) checks that
each of the 99 protocol recordings reached a request comparison in the fresh
workspace. It checks distinct operations and recordings separately, so running
one case twice cannot cover a missing case. When adding a Go protocol vector,
add a generated-client test and update the inventory totals together. Ten
recordings have HTTP error statuses. Some successful responses also contain
errors, such as a failed object in DeleteObjects.

The comparisons cover method, host, escaped path, query, content type, target,
range, create-only condition, Lambda invocation and log headers, and body.
They allow JSON object reordering and query or form parameter reordering. Form spaces may use either `+` or `%20`.
The tests check selected response values and service errors, including the full
DynamoDB item after re-encoding it. Retries and live service acceptance
are outside these comparisons. For RunInstances, a deterministic Go token
provider supplies the same automatic token as Blood's fixed random source.

## Signing

A [separate suite](../../tests/generated/conformance/sigv4_interop_tests.blood)
replays 20 Go SigV4 vectors through the Blood signer. It compares canonical
requests, strings to sign, authorization headers, host, date, session token
and request target. These checks use synthetic credentials and run offline.

## S3 headers

For all 14 S3 requests the [signing check](../../tests/generated/conformance/s3_headers_tests.blood)
replays Go's fixed time, synthetic credentials, identity encoding and SDK
telemetry. It derives the buffered content length and checks the Blood
user agent separately from Go's platform-dependent one. It compares
every recorded header, including the authorization value and signed names.
Header name case and order may vary. Duplicate, unexpected or missing
request fields fail the comparison. The other services use the selected
header checks described above.

DeleteObjects uses the same XML bytes and CRC32 in both clients. Blood
names the algorithm by default. Go omits that header unless the fixture
selects CRC32 explicitly. The query forms `?delete` and `?delete=` both
sign as an empty value.

The [HTTPS peer](../../sdk/transport/loopback.py) also checks the Blood
signer over curl for PutObject, HeadObject, GetObject and DeleteObject.
It verifies both signatures independently using each request's own host
and signed fields. It checks SDK telemetry and curl framing separately.
The [transport tests](../../sdk/transport/s3_headers_tests.blood) compare
every raw response field, including a repeated extension, before decoding.
The [generated client checks](../../tests/generated/conformance/s3_bindings_tests.blood) cover
conditions, version IDs, ETags, metadata, cache policy, content headers,
SSE-KMS and SHA-256. A corrupted body of the same length must fail validation.

The [libcurl signing tests](../../sdk/transport/loopback_tests.blood)
use the same peer to check session credentials on STS, Lambda and S3,
including escaped paths. The peer checks that S3 copy conditions and the
SSE-KMS key ID are present together and covered by the signature.
