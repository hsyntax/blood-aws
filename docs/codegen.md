[blood-aws](../README.md) · [Architecture](architecture.md) · [Verification](verification.md)

# Smithy code generation

Consumers use the committed Blood files. The [generator](../codegen) is an
independent Blood workspace, so it can build before any SDK files exist.
Its only package dependency is Blood's `verify` for tests. Generation reads
local files and needs no AWS credentials, Rust toolchain, JVM or network access.

For the isolated protocol generator evaluation, see the [audit guide](../audit/guizmaii/README.md).

## Regenerate and check

Run these commands from the repository root. The generator writes to the
local checkout even when Blood Boiler compiles it remotely.

```sh
(cd codegen && blood pkg fetch)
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

## Inspect the model inventory

Build the generator once with `make generator`. Inventory mode reads the
[lockfile](../models/models.lock) and pinned JSON models, then writes a
deterministic JSON report to stdout. It does not read or write the SDK tree.

```sh
./target/codegen --inventory > target/inventory.json
./target/codegen --inventory lambda | jq '.services[].operations[] | select(.event_stream)'
```

Each operation lists its full Smithy ID, input, output, merged errors, and
the operation's read-only, idempotency and pagination traits. `selected`
indicates inclusion in the lockfile's operation list. `replay` is the
reviewed transport rule or `Unreviewed`. Neither selection nor the presence
of a trait grants permission to retry. `event_stream` flags a reachable
streaming union, including through recursive shapes. A streaming blob such as
an S3 object does not set it.

The eleven pinned services currently contain 1,475 reachable operations.
The SDK exposes 103 of them. Run [`./target/codegen --coverage`](coverage.md)
to see which remaining operations pass the generator’s individual checks
and which traits or shapes prevent generation. Inventory can inspect a new service pin with
`operations: []` before its endpoint, signing name or protocol emitter is
supported. Generation and `--check` still require reviewed bindings.

## What the generator owns

The lockfile identifies the AWS repository revision, service shape,
version, protocol, SHA-256 digest and enabled operations. The input format
is the [Smithy 2.0 JSON AST](https://smithy.io/2.0/spec/json-ast.html).

1. [Discovery](../codegen/discovery.blood) follows service and resource
   bindings including lifecycle operations. It keeps fully qualified IDs,
   merges service and operation errors and resolves omitted input or output
   to Smithy's Unit shape.
2. The [shape graph](../codegen/shape_graph.blood) indexes the reachable data
   shapes once per service, including recursive collections and implicit
   prelude types. The [service model](../codegen/service_model.blood) rejects
   ambiguous selections, unresolved targets and attempts to emit event streams.
3. [Refinements](../codegen/refinements.blood) check that the DynamoDB model
   still supports the [generated write enums](../aws/dynamodb/generated/unions.blood).
   The nested payloads, required fields and recursive AttributeValue bindings
   must match the codec. A new optional write variant requires review.
4. Service emitters lower selected operations to Blood. The generated
   [STS input](../aws/sts/generated/assume_role.blood) groups both required
   MFA fields in a single optional value. Lambda inherits pagination
   attributes individually from its service. The sorted selection produces
   one [service and layer](../codegen/client.blood) in `generated/client.blood`.

The generator also emits [test-only replay cases](../aws/runtime/generated)
for every selected operation. The [oracle](../codegen/extras.blood) reads
Smithy `readonly` and `idempotent` traits, HTTP methods and reviewed
service-specific exceptions independently of the encoder's retry setting.
For example, UploadPart has stable buffered bytes and a fixed part number.
UploadPartCopy can read a changing source. The [runtime model](../aws/runtime/idempotency_model_tests.blood)
drives the actual clients and checks the requests seen by the backend.
A missing operation fixture fails verification.

The [projection model](../codegen/projection_model_tests.blood) also feeds
synthetic Smithy changes through service discovery, selection and generation
for CreateSecret and GenerateMac. It checks byte-for-byte stability for
reordered and unselected optional members and requires rejection of changes
outside the reviewed contract. The [S3 bucket model](../codegen/s3_bucket_model_tests.blood)
also varies the HTTP routes, authentication, XML structure, header bindings and
empty DeleteBucket response. Run these tests with `make models` or `make check-generated`.

| Protocol | Selected operations | Generated behavior |
| --- | --- | --- |
| [AWS JSON 1.0](../codegen/dynamodb_core.blood) | [All 15 supported DynamoDB operations](../aws/dynamodb/generated) | Ordered structures, JSON readers and writers, batch and transaction limits, [table projections](../codegen/dynamodb_tables.blood), pagination checks and [BatchGetItem](../codegen/dynamodb.blood) |
| [AWS JSON 1.1](../codegen/aws_json.blood) | [Secrets Manager](services/secretsmanager.md) and [KMS](services/kms.md) | JSON target headers, version tokens and stage maps, sensitive fields, binary payloads and MAC lengths |
| [AWS JSON 1.1](../codegen/ssm.blood) | [SSM Parameter Store](services/ssm.md) | Sensitive values, typed parameters, single reads, partial batches and versioned writes |
| [REST XML](../codegen/s3.blood) | [All 19 supported S3 operations](../aws/s3/generated) | Labels, queries, headers, payloads, XML fields, expected status, [bucket bindings](../codegen/s3_bucket.blood) and [original object API bindings](../codegen/s3_core.blood) |
| [EC2 Query](../codegen/ec2_query.blood) | [Instance, network and volume operations](../aws/ec2/generated) | Numbered form fields, nested ingress rules, instance tags, launch templates, XML paths, pagination and token-aware retries |
| [REST JSON](../codegen/rest_json.blood) | [42 Lambda operations](../aws/lambda/generated) | [GET bindings](../codegen/get_bindings.blood), repeated query parameters, header enums, raw byte payloads, JSON records, maps and markers |
| [REST JSON](../codegen/sso.blood) | [SSO](../aws/sso/generated) and [SSO OIDC](../aws/ssooidc/generated) | Bearer header, role credentials, refresh grant and sensitive error handling |
| [AWS Query](../codegen/sts.blood) | [STS](services/sts.md) | GetCallerIdentity and both role exchanges, authentication traits, form parameters, nested credentials and timestamps |
| [AWS Query](../codegen/ses.blood) | [SES v1](services/ses.md) | Numbered recipients, text and charset fields, strict response envelope and modeled wire error codes |

The 40 Lambda reads described below expose every supported member of
their request and response shapes. Review their generated API diff on model
updates. Other operations expose a reviewed subset of their model. The
[EC2 projection](../codegen/ec2.blood) maps a single count to both launch
bounds and generates [instance and state-change decoding](../codegen/ec2_xml.blood).
The model omits EC2 errors, so the generator preserves the reviewed codes
and fails if a later model starts declaring them. The [Lambda projection](../codegen/lambda.blood)
keeps function failures in successful invocation results and generates
classifiers for modeled service failures. Shared Blood code handles endpoint
routing, credentials, signing, transport, retries, nested DynamoDB values and
actions, bounded XML parsing, range validation and transfers.

## Control plane bindings

The generator checks all 209 endpoint examples in the KMS, Secrets Manager,
SSM and SES models. It also checks the standard regional host and custom
override for each supported partition. SES uses `email` in the hostname
and `ses` in the signing scope. These clients expose standard HTTPS and
explicit overrides. Lambda’s FIPS and dual-stack options remain specific
to Lambda.

The [AWS JSON 1.1 emitter](../codegen/aws_json.blood) validates the selected
members, wire types, modeled bounds and sensitivity traits before generating
each client. The [shared runtime](../aws/jsonrpc) handles the target header,
bounded JSON responses and redacted service errors. KMS verifies the
algorithm and decoded byte count. The Secrets Manager layer requires
`std.sys.Random` to supply a version token when the caller omits one on either write.
The [version projection](../codegen/secret_versions.blood) checks the key,
list and element shapes against the bounds enforced by the
[decoder](../aws/secretsmanager/versions.blood).

The [SSM emitter](../codegen/ssm.blood) checks the shared parameter
record, list element targets, length bounds, sensitivity, enum mappings
and boolean defaults. The [projection model](../codegen/ssm_projection_model_tests.blood)
tests those bindings across all three operations.

The [EC2 ingress emitter](../codegen/ec2_ingress.blood) validates nested
numbered query bindings and keeps all four ingress source collections
visible to the caller. The reader rejects unknown permission children so
a new source category cannot appear to be an empty rule.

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

The [inventory emitter](../codegen/ec2_inventory.blood) generates the public
records and decoders for VPCs, subnets, interfaces, route tables and volumes.
It checks nested target shapes, XML row names, scalar types and query names.
For example, volume and attachment `State` both use the XML name `status`.
The [generator model](../codegen/ec2_inventory_model_tests.blood) exercises
compatible renames alongside malformed requests, responses and paginators.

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
pins the three EC2 operations, Invoke and ListFunctions against the handwritten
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
   For `sso-oidc`, save the file as `models/ssooidc.json` and remove the
   `smithy.api#examples` traits before hashing to exclude sample tokens.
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

## Generating Lambda reads

The 40 [Lambda reads](services/lambda.md) added after v0.2.0 share one path through the
[service model](../codegen/service_model.blood). The [read checks](../codegen/read_plan.blood)
require a reviewed read-only policy and a modeled read-only GET. Generation
fails for unsupported operation traits, authentication changes, conflicting
bindings, invalid pagination members or an unsupported success status.

For `GetFunction`, `GetFunctionConfiguration` and `GetLayer`, the generator
accepts Smithy waiter metadata without emitting polling helpers. The
[Blood model](../codegen/lambda_read_model_tests.blood) checks 360 combinations
of operation identity, waiter annotation, HTTP method, read-only marker and
authentication or unknown traits. A waiter never grants replay permission.

The [type emitter](../codegen/public_types.blood) walks the selected shapes
and shares definitions in [read_types.blood](../aws/lambda/generated/read_types.blood).
Inputs use closed enums. Unknown output enum values preserve their
original string or integer in `.Unknown`. Enum-keyed maps also preserve
future keys. A decoder rejects duplicate map keys and duplicate entries
in lists marked `uniqueItems`.
Required members become direct fields, including nested records. Decoders
reject missing and null required values. Optional collections distinguish
an omitted field from an empty collection. A member-specific map length
limit applies only at that use site. Boolean and integer output defaults
must match the target and its bounds. A null member default cancels the
target default, preserving absence separately from explicit false or zero.
The [scalar decoders](../aws/lambda/scalars.blood) preserve epoch seconds
as exact signed nanoseconds in `std.time.Timestamp`. They reject excess
precision and overflow. Counters stay unsigned unless the modeled range
explicitly allows negative values. Doubles require finite modeled bounds.
The decoders check JSON types, duplicate keys, lengths and numeric bounds.
They skip unknown fields and do not check output string patterns.
Unsupported recursive, sparse and streaming shapes stop generation.

The [GET emitter](../codegen/get_bindings.blood) validates required path
labels and constrained query values before sending. It binds each label
once, separates fixed query pairs from the path and leaves escaping to the
signer. The required layer version explicitly clears its target’s zero default.
Alias patterns use equivalent expressions without lookahead. Changes to
these modeled patterns require review. Lambda’s event source mapping UUID
has a modeled width of 36 and an additional hexadecimal format check.
A slash inside a resource or durable execution ARN is
data in a single path segment. The signer encodes it as `%2F`.
Optional boolean queries preserve explicit false. Defaulted queries omit
the modeled default. Date-time filters use UTC and reject precision finer
than a millisecond to prevent silent truncation.
The Invoke and ListFunctions projections retain their original wire behavior.

During generation and `--check`, the [endpoint evaluator](../codegen/endpoint_rules.blood)
checks the regional rules against all 71 [Lambda model cases](../models/lambda.json).
The [endpoint generator](../codegen/endpoint_runtime.blood) also checks every
supported option combination against reviewed HTTPS templates. It emits
[partition suffixes and runtime tests](../aws/core/generated) as part of
Lambda generation. The [resolver](../aws/core/lambda_endpoints.blood) applies
those suffixes when choosing the standard, FIPS or dual-stack host. Custom
origins must pass the existing endpoint validation. Global endpoints and
signing overrides remain outside this resolver’s scope.

## Expanding coverage in parallel

Use the [coverage report](coverage.md) to separate operations awaiting review
from work on data shapes, HTTP bindings and service endpoints. Keep an independent set of [Go fixtures](../aws/interop) and [replay tests](verification.md)
for each new operation. Integrate the reviewed selection and regenerate once
the types, bindings and fixtures agree. Event streams require a separate
transport capability.
