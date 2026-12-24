[blood-aws](../README.md) · [Architecture](architecture.md) · [Verification](verification.md)

# Smithy code generation

Consumers use the committed Blood files. The [generator](../codegen) is an
independent Blood workspace, so it can build before any SDK files exist.
It has no package dependencies. Generation reads local files and needs no
AWS credentials, Rust toolchain, JVM or network access.

## Regenerate and check

Run these commands from the repository root. Use `BLOOD_REMOTE=always` on
a machine configured for Blood Boiler. The compiler runs on the worker and
the resulting generator writes into the checkout on the client.

```sh
make generate
make generate SERVICE=s3
make check-generated
make test
```

`make generate` validates the selected models and renders all outputs in memory
before writing changed files. It leaves identical files untouched. Remove a
retired operation's generated file explicitly. `make check-generated` fails on
missing, changed or extra generated sources, runs bootstrap and drift checks
in a temporary directory, and tests, type-checks and lints the generator.
For a quick read-only check with the current binary, use
`./target/codegen --check` or `./target/codegen --check dynamodb`.

## What the generator owns

The [lockfile](../models/models.lock) identifies the AWS repository revision,
service shape, version, protocol, SHA-256 digest and enabled operations.
The input format is the [Smithy 2.0 JSON AST](https://smithy.io/2.0/spec/json-ast.html).
The generator validates the service identity, signing name and endpoint
prefix, resolves selected operations and their structures, and emits one
source file per operation in the service's namespace.

The generator also emits [test-only replay cases](../aws/runtime/generated)
for every selected operation. The [oracle](../codegen/extras.blood) reads
Smithy `readonly` and `idempotent` traits, HTTP methods and reviewed
service-specific exceptions independently of the encoder's retry setting.
For example, UploadPart has stable buffered bytes and a fixed part number.
UploadPartCopy can read a changing source. The [runtime model](../aws/runtime/idempotency_model_tests.blood)
drives the actual clients and checks the requests seen by the backend.
A missing operation fixture fails verification.

| Protocol | Selected operations | Generated behavior |
| --- | --- | --- |
| [AWS JSON 1.0](../codegen/dynamodb.blood) | [BatchGetItem](../aws/dynamodb/generated/batch_get_item.blood) | Structures, key limit, JSON writer and reader using the existing AttributeValue codecs |
| [REST XML](../codegen/s3.blood) | [Ten S3 operations](../aws/s3/generated) | Selected input and output members, labels, query, headers, payload, XML field mapping and expected status |
| [AWS Query](../codegen/sts.blood) | [GetCallerIdentity](../aws/sts/generated/get_caller_identity.blood) | Empty input, action, API version and string result fields |

This is a selected subset. Optional S3 fields outside the projection are
omitted. The Query emitter supports this one parameterless operation.
Existing clients, including EC2 and Lambda, retain their handwritten codecs.
The SDK owns endpoint routing, credential resolution, signing, transport,
replay policy, XML scanning and transfer orchestration.

## Lessons applied from Rust

- The [smithy-rs generator](https://github.com/smithy-lang/smithy-rs) and
  [AWS SDK for Rust](https://github.com/awslabs/aws-sdk-rust) separate model
  processing from client use. Blood keeps the protocol emitters separate
  from services and layers. Applications can upgrade generated clients
  without installing the generator.
- Rust's [paginator design](https://smithy-lang.github.io/smithy-rs/design/rfcs/rfc0008_paginators.html)
  informs the lazy `input.next_page(page)?` helpers. A step preserves request
  options and performs no I/O. ListParts reads the Smithy pagination trait.
  ListObjectVersions and ListMultipartUploads use explicit paired markers.
  ListParts requires increasing numeric markers. Paired cursors reject
  immediate duplicates. Callers control the total page budget.
- As in the [Rust error handling guide](https://docs.aws.amazon.com/sdk-for-rust/latest/dg/error-handling.html),
  callers can recognize modeled errors and retain unknown codes. For example,
  `dynamodb.BatchGetItemError.classify(err)` returns `.Some(.Other(code))`
  for an unrecognized service code and `.None` for transport errors.
  The original `aws.Error` retains status and message.
- Rust's [ByteStream retryability rules](https://docs.rs/aws-smithy-types/latest/aws_smithy_types/byte_stream/struct.ByteStream.html)
  distinguish reusable bytes from single-use sources. A Blood UploadPart retry
  reuses the buffered part. It never calls the source twice for one part.
  The commit step has a separate unknown-outcome error.

## Update a model

1. Choose a reviewed commit from [aws/api-models-aws](https://github.com/aws/api-models-aws).
   Copy the three files from `models/<service>/service/<version>/<service>-<version>.json`
   into `models/<service>.json` without reformatting. Review the license and notice.
2. Update the shared revision and digests in the lockfile using
   `sha256sum models/*.json`. Review changed shapes and protocol traits.
3. To add an operation, extend the relevant emitter and allowlist, provide
   the service method and layer, and define the retry policy. Add a typed
   request and successful response to the replay model. Include tests
   for both successful and failed responses, plus a wire fixture where available.
4. Regenerate, inspect the diff, run `make check-generated`, then exercise the
   SDK, mock and both signed transports. A model change alone cannot enable
   an operation or alter the application's backend.
