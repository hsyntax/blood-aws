# Generated clients against the Go SDK

Run `make check-generated` from the repository root.
The tests read the [checked-in Go v2 recordings](../../tests/interop/fixtures)
directly. Each call goes through the freshly generated service's `Live` implementation,
`aws.Call.Live` and endpoint resolution. A pass-through signer and an in-memory
transport capture one request and replay the recorded response. The tests use
synthetic inputs and need no credentials.

| Service | Calls exercised |
| --- | --- |
| DynamoDB | GetItem with nested attributes and binary values, PutItem with a failed condition |
| EC2 | DescribeInstances with repeated filter values and a page token |
| Lambda | ListFunctions with a page token, GetFunctionConcurrency with an ARN and a zero result |
| S3 | PutObject, HeadObject, GetObject, DeleteObject, DeleteObjects and ListObjectsV2 across 14 recordings |
| KMS | GenerateMac with binary input and output |
| Secrets Manager | CreateSecret, GetSecretValue with and without a version, PutSecretValue, DescribeSecret and DeleteSecret |
| SES | SendEmail with multiple destinations and escaped form fields |
| SSM | GetParameter with decryption and a version selector, GetParameters with missing names and PutParameter with encryption |
| STS | AssumeRole with escaped form values and XML credentials |

The comparisons cover method, host, escaped path, query, content type, target,
range, create-only condition and body. They allow JSON object reordering and
query or form parameter reordering. Form spaces may use either `+` or `%20`.
The tests check selected response values and service errors, including the full
DynamoDB item after re-encoding it. Retries and live service acceptance
are outside these comparisons.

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
including escaped paths and copy conditions. The [transport guide](../../sdk/transport/README.md)
describes the header combinations refused on older libcurl versions.
