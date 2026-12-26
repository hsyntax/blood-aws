# Smithy SDK

The [root workspace](../workspace.blood) publishes the runtime under
`sdk/aws`, the generated services under `sdk/aws/<service>`, the generator
under `sdk/codegen` and the buffered libcurl transport under `sdk/transport`.

## Generation

The [model lock](../models/models.lock) pins the model digest, version and
protocol. Its operation selections are used only by the previous SDK.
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

## Runtime

[Call.Live](aws/call.blood) resolves endpoints and invokes the signer and
transport. Supply credentials using `aws.CredentialsProvider`. The
[inventory example](probe/main.blood) uses a fixed temporary session.
The optional retry layers all consult [reviewed operations](codegen/replay.blood).
Unknown operations and unsafe writes get a single attempt. RunInstances
requires a caller-supplied nonempty client token for replay. Lambda Invoke
requires DryRun. The SDK applies the replay decision to S3 region redirects
and endpoint rediscovery too.

Generated paginators remember the starting token and every distinct token.
They stop before asking for a page a second time. Map tokens are compared
independently of key order. Memory grows with the number of distinct
tokens. Applications should still bound work when draining large inventories.

## Origin

Based on [guizmaii-opensource/blood-aws at 0dba515](https://github.com/guizmaii-opensource/blood-aws/tree/0dba515f041e0038d2b4e97ae1ecf1697a3bf86b).
This fork changes protocol matching, XML bindings, retries, pagination,
package paths and versions. The [original notices](NOTICE) and
[license](LICENSE) accompany the source. The original imported files are
recorded in Git commit `87c250c`.
