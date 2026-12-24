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
source file per operation in the service's namespace. It follows resource
references from the service, including nested resources and lifecycle
operations. Lambda binds `Invoke` and `ListFunctions` through its Function
resource. The generator resolves pagination attributes individually, so
`ListFunctions` inherits its marker names and page size from the service. The sorted operation list
also produces the [service and layer](../codegen/client.blood) in `generated/client.blood`.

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
| [AWS JSON 1.0](../codegen/dynamodb_core.blood) | [All ten supported DynamoDB operations](../aws/dynamodb/generated) | Ordered structures, JSON readers and writers, batch and transaction limits, pagination checks and [BatchGetItem](../codegen/dynamodb.blood) |
| [REST XML](../codegen/s3.blood) | [All 15 supported S3 operations](../aws/s3/generated) | Labels, queries, headers, payloads, XML fields, expected status and [original object API bindings](../codegen/s3_core.blood) |
| [EC2 Query](../codegen/ec2_query.blood) | [DescribeInstances, RunInstances and TerminateInstances](../aws/ec2/generated) | Numbered form fields, launch templates, network overrides, XML paths, pagination and token-aware retries |
| [REST JSON](../codegen/rest_json.blood) | [Lambda Invoke and ListFunctions](../aws/lambda/generated) | URI labels, query parameters, header enums, raw byte payloads, JSON records and markers |
| [AWS Query](../codegen/sts.blood) | [STS](services/sts.md) | GetCallerIdentity and both role exchanges, authentication traits, form parameters, nested credentials and timestamps |

Each operation exposes a reviewed subset of the model. A new optional field
in a model update does not expand the public API automatically. The
[EC2 projection](../codegen/ec2.blood) maps a single count to both launch
bounds and generates [instance and state-change decoding](../codegen/ec2_xml.blood).
The model omits EC2 errors, so the generator preserves the reviewed codes
and fails if a later model starts declaring them. The [Lambda projection](../codegen/lambda.blood)
keeps function failures in successful invocation results and generates
classifiers for modeled service failures. Shared Blood code handles endpoint
routing, credentials, signing, transport, retries, nested DynamoDB values and
actions, bounded XML parsing, range validation and transfers.

## Generated XML response decoders

The [XML emitter](../codegen/xml.blood) generates direct child lookups,
nested structure decoders, required and optional strings and timestamps,
and wrapped or flattened lists of strings or structures. Member
`xmlName` traits control wire labels independently of Blood field names.
Each service selects its envelope, list item convention, public projection
and validation hooks. Unsupported bindings and ambiguous wire names fail
generation.

The [S3 projection](../codegen/s3_xml.blood) decodes the nine XML success
responses under their modeled roots. It distinguishes flattened list
siblings from singleton fields and generates the object summary and
per-key delete error types. The [S3 runtime](../aws/s3/xml_codec.blood)
handles the error envelope, including errors embedded in HTTP 200 replies.
Request XML escaping, checksums and binary response handling stay separate.

The EC2 projection reads wrapped collections in wire order. DescribeInstances
flattens reservations into the public instance list. TerminateInstances reads
only the current state. The generated bindings preserve the raw launch time
and the existing instance ID, launch count and pagination checks. EC2 accepts
the modeled namespace with or without the trailing slash.

The [STS projection](../codegen/sts.blood) generates all three success
decoders and emits [shared XML types](../aws/sts/generated/xml.blood) once.
The generated code checks the operation's response and result wrappers,
then reads only the modeled fields under each parent. Successful role
responses must include credentials. GetCallerIdentity requires all three
identity fields. These checks strengthen the optional Smithy output members
to preserve the public Blood API.

The [shared reader](../aws/xmlcodec) uses Blood's XML scanner. It builds a
bounded index of elements, checks closing names and namespace scopes, and
keeps repeated list items in document order. Unknown branches are validated
but cannot satisfy a modeled path. STS limits a response to 64 KiB, 16 levels,
4,096 elements and 32 attributes per element. The reader also handles the
common AWS Query error envelope.

The projection treats both `SecretAccessKey` and `SessionToken` as sensitive,
including when the pinned model omits a sensitivity marker. Credential
types and role outputs omit `Show`. The generated decoder calls
[handwritten credential validation](../aws/sts/roles.blood) before returning.
The service retains its error redaction policy. The [role providers](credentials.md)
own refresh and expiration decisions.

## Protocol compatibility

The [parity test](../aws/runtime/protocol_parity_tests.blood) records calls to
all nine previously handwritten DynamoDB operations and five S3 operations.
Its expectations were verified against the original clients at
[`0530799`](https://github.com/hsyntax/blood-aws/commit/0530799de4098c6cb3e4f80daee863e9e162a6a6).
The [EC2 and Lambda parity test](../aws/runtime/compute_parity_tests.blood)
pins the five remaining operations against the handwritten
[v0.2.0 clients](https://github.com/hsyntax/blood-aws/tree/v0.2.0/aws).
Run `make parity` to compare the current clients with those fixed expectations
and the independent [AWS SDK for Go v2 fixtures](../aws/interop). CI uses the
committed fixtures and needs no historical Git checkout or Go toolchain.

The test checks exact body bytes, raw paths and query values, headers, response
limits and retry flags. It also checks typed outputs, decoded service errors
and invalid success responses. For example, GetObject, PutObject and
DeleteObject continue to omit the model's optional `x-id` hint to keep the
same signed request targets. Query and Scan preserve empty-page behavior and
binary cursors. TransactWriteItems leaves retries to the token-aware service.

The [Go comparisons](../aws/runtime/compute_go_interop_tests.blood) allow
EC2 form fields in different orders and equivalent space encodings. The
v0.2.0 test checks exact bytes independently. Lambda retains two deliberate
differences from Go for compatibility with existing signed requests. Blood
includes the trailing slash on `ListFunctions` and sends `application/json`
on `Invoke`. Go omits the slash and sends `application/octet-stream`.

For another migration, run the same recording test on the handwritten revision
before removing its bindings. Review any difference against the AWS SDK
fixtures, then regenerate and run the test again. Keep its expected requests
independent of code generation.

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
   Copy each service model from `models/<service>/service/<version>/<service>-<version>.json`
   into `models/<service>.json` without reformatting. Review the license and notice.
2. Update the shared revision and digests in the lockfile using
   `sha256sum models/*.json`. Review changed shapes and protocol traits.
3. To add an operation, extend the relevant emitter and allowlist and provide
   an explicit [transport replay policy](../codegen/replay.blood). Add a typed
   request and successful response to the replay model. Follow the
   [operation test checklist](verification.md#adding-an-operation) for examples,
   unit and property tests, stateful models and independent wire fixtures.
4. Regenerate, inspect the diff, run `make check-generated`, then exercise the
   SDK, mock and both signed transports. A model change alone cannot enable
   an operation or alter the application's backend.
