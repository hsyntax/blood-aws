# Smithy SDK

The [root workspace](../workspace.blood) publishes the runtime under
`sdk/aws`, the generated services under `sdk/aws/<service>`, the generator
under `sdk/codegen` and the buffered libcurl transport under `sdk/transport`.

## Generation

The [model lock](../models/models.lock) pins the model digest, version and
protocol. Every operation in a pinned service is generated. The separate
[probe registry](../tests/conformance/conformance.json) only controls verification.
`make generate` stages the runtime and generator without generated clients.
A Blood [export test](../tools/smithy/export_tests.blood) plans and renders
each model, checks its digest and rejects skipped operations. The
[driver](../tools/smithy/generate.py) verifies each returned file before
writing it. This keeps generation on the Boiler worker while only the
maintainer's checkout is updated. Use a regular Blood binary in environments
without Boiler. The separate `make generator` target builds the standalone
`target/codegen` CLI.

Run `make check-generated` after regeneration. It checks byte stability and
compiles new packages together before exercising them. It also checks both
the large-service rendering path used for EC2 and the compiler-derived
clients. Seven additional packages from the upstream test suite use its
older model pin `b62fee37db08daa9e8155b8217b59c755bf40ea0`. They are
Bedrock Runtime, EventBridgeV2, IAM, S3 Control, Scheduler, SNS and SQS.
They exercise upstream features including RPC v2 CBOR. They are outside the
eleven-service regeneration and coverage totals.

## Generated types and validation

Pinned clients use native enums. For example, `aws.s3.ChecksumAlgorithm.CRC64_NVME`
encodes as `CRC64NVME`. Use `from_str` and `as_str` to convert between a
wire value and an enum. A newer value round-trips through `Unknown(str)`.

Operations with known service errors have their own classifier. For example,
`aws.dynamodb.error.PutItemError.classify(err)` returns
`.Some(.ConditionalCheckFailedException(detail))` for a failed condition.
The payload can include the previous item. Other service codes give
`.Some(.Other(code))` and local failures give `.None`. Keep the original
`aws.Error` for status and retry metadata. Operations without known codes
use it directly. The [EC2 supplement](codegen/error_classifiers.blood)
scopes additional codes to their Smithy operation IDs.

The [generator](codegen/validation.blood) applies numeric bounds from
Smithy members and shapes, including fields in nested structures and
collections. A violation fails before sending an input or returning a
decoded response. Additional rules cover nonnegative DynamoDB Scan and
Query counts. Query decoders check the operation's XML envelopes, and
REST XML decoders check explicit document names. Shared JSON documents
reject error discriminators on successful responses. Raw payloads such
as Lambda Invoke remain opaque.

## Runtime

[Call.Live](aws/call.blood) resolves endpoints and invokes the signer and
transport. Supply credentials using `aws.CredentialsProvider`. The
[inventory example](probe/main.blood) wires the [default provider](providers/README.md)
to the [pooled transport](transport/README.md). Use [aws.roles](roles/README.md)
for renewable STS credentials.

### Buffered requests

`aws.Config.retry_policy` defaults to three attempts within 30 seconds for
each buffered `Call.Live.send`. Signing, backoff and dispatch share the
deadline. A blocking credential provider can finish late. The transport
checks the remaining time again before sending. Set `max_attempts` to 1
to disable retries. Uploads started through `begin` are sent once.

An explicit outer `Call.Retry`, `Call.Retry.Adaptive` or `Call.Retry.Simple`
owns the retry budget and overrides the live policy. Place the retry layer
outside optional redirect, discovery and S3 Express layers to share one
deadline across the sends they perform.
All strategies consult [reviewed operations](codegen/replay.blood).
Unknown operations and unsafe writes get a single attempt. RunInstances
requires a caller-supplied nonempty client token for replay. Lambda Invoke
requires DryRun. The SDK applies the replay decision to S3 region redirects
and endpoint rediscovery too.

The curl response limit defaults to 16 MiB, or 64 MiB for S3 GetObject.
Wrap a call in `provide { aws.Call.ResponseLimit(bytes) }` to change it
for that scope. The transport's `Options.max_response_bytes` remains an
upper bound on every attempt.

STS, SES, SSM, KMS and Secrets Manager service errors retain HTTP status,
retryability, a bounded numeric retry delay and modeled or recognized
common error names. Unrecognized names become `Unknown`.
The runtime discards the original message, headers
and body. Clearing temporary buffers cannot erase all parser or compiler
copies. Selected operations also check input combinations and bind replies
to request fields. These checks cover specific contracts across the
[JSON](aws/validation_json.blood), [Query](aws/validation_query.blood) and
[REST](aws/validation_rest.blood) protocols.

Construct an S3 read with `aws.ByteRange.new(offset, length)` or
`aws.ByteRange.starting_at(offset)`. The reply exposes `aws.ContentRange`.
Use `aws.CopySource.new(bucket, key, version_id)` with an unescaped key.
UploadPartCopy accepts `aws.ClosedByteRange.new(first, last)`, with both
endpoints inclusive.

For an explicit S3 byte range, GetObject expects the entire requested
interval. If S3 shortens a valid 206 reply at the end of the object, the
client returns `InvalidRange` with status 416. Use an open-ended range
such as `bytes=100-` to read through the last byte. A streaming transport
is responsible for checking the length of the body as it arrives.

See [diagnostics and mocks](../docs/diagnostics.md) for observing final
outcomes and scripting calls, and [DynamoDB helpers](../docs/dynamodb.md)
for attributes, batches, transactions and clock probes.

### Pagination

Generated paginators remember the starting token and every distinct token.
They stop before asking for a page a second time. If a response claims
more pages through `IsTruncated`, a missing or repeated required token
fails as `MalformedResponse`. Map tokens are compared
independently of key order. Memory grows with the number of distinct
tokens. Applications should still bound work when draining large inventories.

## Custom endpoints

`aws.Config.from_env()` reads `AWS_ENDPOINT_URL` and overrides for individual
services. Use the uppercase SDK ID with spaces replaced by underscores, for
example `AWS_ENDPOINT_URL_S3` or `AWS_ENDPOINT_URL_SECRETS_MANAGER`. The
service value wins over the global one. Set
`AWS_IGNORE_CONFIGURED_ENDPOINT_URLS=true` to ignore both. Service overrides
take an origin without user information, path, query or fragment. Use HTTPS
for the curl transport. A custom transport can also handle loopback HTTP.

Custom endpoints bypass discovery and S3 region redirects for the selected
service. The built-in provider uses its own SSO endpoints and a separate
metadata channel. Keep credential exchanges on trusted endpoints.

## Origin

Based on [guizmaii-opensource/blood-aws at 0dba515](https://github.com/guizmaii-opensource/blood-aws/tree/0dba515f041e0038d2b4e97ae1ecf1697a3bf86b).
This fork changes protocol matching, XML bindings, retries, pagination,
package paths and versions. The [original notices](NOTICE) and
[license](LICENSE) accompany the source. The original imported files are
recorded in Git commit `87c250c`.
