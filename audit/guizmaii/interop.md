# Generated clients against the Go SDK

Run `audit/guizmaii/run.sh sdk/codegen/inventory_tests.blood --show-output` from the repository root.
The tests read the [checked-in Go v2 recordings](../../selective/aws/interop/fixtures)
directly. Each call goes through the freshly generated service's `Live` implementation,
`aws.Call.Live` and endpoint resolution. A pass-through signer and an in-memory
transport capture one request and replay the recorded response. The tests use
synthetic inputs and need no credentials.

| Service | Calls exercised |
| --- | --- |
| DynamoDB | GetItem with nested attributes and binary values, PutItem with a failed condition |
| EC2 | DescribeInstances with repeated filter values and a page token |
| Lambda | ListFunctions with a page token, GetFunctionConcurrency with an ARN and a zero result |
| S3 | GetObject with Unicode, a range or a missing key, conditional PutObject, ListObjectsV2 with XML entities |
| SSM | GetParameter with decryption and a version selector |
| STS | AssumeRole with escaped form values and XML credentials |

The comparisons cover method, host, escaped path, query, content type, target,
range, create-only condition and body. They allow JSON object reordering and
query or form parameter reordering. Form spaces may use either `+` or `%20`.
The tests check selected response values and service errors, including the full
DynamoDB item after re-encoding it. Signatures, transport headers, optional
checksums, retries and live service acceptance remain outside this comparison.
