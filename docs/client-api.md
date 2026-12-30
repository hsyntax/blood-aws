[blood-aws](../README.md) · [Installation](installation.md) · [Configuration](configuration.md)

# Using the unified clients

[Install all SDK packages](installation.md) at the same version.

Provide one `Live()` layer per AWS service over the transport of your choice.
The [shared example](../examples/common/sample.blood) runs the same operations
with curl, native and mock. The service owns the AWS protocol. The transport
owns credentials, signing, timeouts and retries.

```blood
priv fn read_metadata() -> s3.HeadObjectOutput needs { aws.Transport } fails { aws.Error } {
    provide { s3.Live() } {
        s3.Client.head_object(s3.HeadObjectInput { bucket: "files", key: "report" })?
    }
}
```

## EC2 inventory additions on main

Custom implementations of `ec2.Client` need the five new
[network and volume methods](services/ec2.md#network-and-volume-inventory).
Consumers of `ec2.Live()` get them automatically.

## Bucket operations on the development branch

Custom implementations of `s3.Client` need the [four bucket methods](services/s3.md#general-purpose-buckets).
Custom transports must reject requests when `aws.Request.required_region` is
present and differs from the configured signing region. CreateBucket uses
this check to keep its XML payload consistent with the regional endpoint.

## Upgrading from v0.3.0

Use Blood 0.0.27 with its matching standard library. For curl and mock, pin all SDK
dependencies to `github:hsyntax/blood-aws@v0.4.0`. For native, follow the
[backend instructions](installation.md#2-add-a-backend) to select a compatible
revision and provide TLS. Update the capability grants, run `blood pkg lock` and rebuild.

- Add `Fs` to `aws.runtime` and `aws.curl` for live clients. The `aws.native`
  grant already includes it. Mock-only consumers need no new permissions.
- Check the default profile or `AWS_PROFILE` on hosts that use ECS or EC2 roles.
  The provider now checks for [SSO](credentials.md#iam-identity-center-sso)
  before metadata. A configured SSO profile with an unusable login returns a
  credential error.
- If you supplied `aws.runtime.MetadataTransport`, provide
  [`aws.runtime.Attempt`](../aws/runtime/transport.blood) instead.
  `DefaultCredentials` also needs `std.sys.Random` and `std.sys.Fs`.
  The standard curl and native backends handle this wiring.
- Update exhaustive matches on `aws.RequestAuth` for `SsoBearer`, `SsoOidc`
  and `Metadata`. Custom backends must honor `Request.destination` and keep
  metadata requests on the [validated link-local endpoints](../aws/runtime/metadata.blood).

## Upgrading from v0.2.0

Apply the v0.3.0 upgrade steps above as well.
Review these changes if you implement service layers or handle errors directly.

- Custom implementations of `lambda.Client`, `ec2.Client`, `sts.Client` and
  `dynamodb.Transactions` must provide the new methods. To simulate AWS
  responses without implementing each method, use `aws.mock.Backend` under
  the service's `Live()` layer.
- Update exhaustive matches on `lambda.InvokeError`. It recognizes 45
  modeled errors, up from nine in v0.2.0.
- Custom transports must honor `Request.path_segments` for Lambda and
  `Request.auth` for STS web identity. See the
  [request contract](../aws/core/types.blood).
- Blank DynamoDB index names and expressions now fail validation before
  dispatch. Omit optional values you do not use.

If upgrading from v0.1.0, also apply the changes below.

## Migrating from the split clients

| Previous code | Replacement |
| --- | --- |
| `s3.ExtendedClient`, `s3.Multipart` | [`s3.Client`](../aws/s3/generated/client.blood) |
| `dynamodb.ExtendedClient`, `dynamodb.BatchClient` | [`dynamodb.Client`](../aws/dynamodb/generated/client.blood) |
| `ExtendedLive()`, `BatchLive()`, `MultipartLive()`, `Client.Live()`, `ExtendedClient.Live()` | Provide `s3.Live()` or `dynamodb.Live()` once and remove duplicate entries from `needs` and `provide` |
| `s3.ListObjectsV2Output.objects` | `contents` |
| `s3.DeleteObjectOutput.delete_marker` | `Option<bool>` distinguishes an absent header from explicit false |
| `ec2.Instance.id` | `instance_id`. The remaining instance fields are `Option<str>` |
| `lambda.Function.name`, `arn` | `function_name`, `function_arn` |
| `lambda.InvokeInput.log_tail` | Set `log_type: .Some(.Tail)` for logs. Omit it to preserve the old default. `.Some(.None)` explicitly sends the value `None` |
| `lambda.InvokeOutput.status` | `status_code` |

Operation inputs and outputs support equality. Optional fields default to
`.None`. Collection results such as S3 listings and Lambda functions default
to empty vectors. Required payloads and keys still have to be supplied.

For tests, use [`aws.mock.Backend`](../aws/mock) under the same service layer
as production. A custom implementation of a formerly split service must now
implement all methods on that service's `Client`.

[DynamoDB transactions](services/dynamodb.md#transactional-writes) and
[S3 presigning](presigning.md) require separate capabilities. Keep those
layers only where you use them. Upload sources and download sinks remain
application-provided.

## Response metadata

The [metadata types](../aws/core/metadata.blood) and
[diagnostic layers](../aws/core/diagnostics.blood) ship in `aws` and work
with mock, curl, native and custom transports.

Provide `aws.Capture` alongside the service's `Live()` layer. Use `try` to
keep the typed result while reading metadata, including on service errors.
The backend can stay at the application root. For a full `blood check` of
the S3 example, grant the S3 package `.Clock` for its presigner. Capturing
metadata itself needs no clock.

```blood
priv fn fetch_object(input: s3.GetObjectInput)
    -> (Result<s3.GetObjectOutput, aws.Error>, Option<aws.ResponseMetadata>)
    needs { aws.Transport } {
    provide { aws.Capture, s3.Live() } {
        let result = try s3.Client.get_object(input)
        let events = aws.Captured.drain()
        let metadata: Option<aws.ResponseMetadata> = if events.is_empty() { .None } else { events[0].response }
        (move result, move metadata)
    }
}
```

Each generated operation makes at most one logical `Transport.send`. If the
client rejects input before sending, the drain is empty. Otherwise there is
one `aws.Diagnostic` with a service label and an optional `response`.

| Outcome | `event.response` |
| --- | --- |
| HTTP response, including a service error or a body the client cannot decode | `.Some(metadata)` with the actual HTTP status |
| Transport fails without returning a response, including a credential error | `.None` |

The hook runs before decoding. An HTTP 200 can still be a service error.
Use the typed result and [error classifier](#errors-and-retries) to decide
whether the operation succeeded. Transport retries produce only the response
or failure returned by the backend. Earlier attempts are invisible, even
when the last one fails. Helpers that make multiple sends, such as multipart
uploads and DynamoDB transaction retries, produce one event per send.

### Reading the fields

Low-level callers can also use `response.metadata()` directly. The same
`aws.ResponseMetadata` fields apply to all services.

| Field | Meaning |
| --- | --- |
| `status` | HTTP status as a `u16` |
| `request_id` | First present spelling in priority order `x-amzn-requestid`, `x-amz-request-id`, `x-amzn-request-id` |
| `extended_request_id` | S3 extended ID from `x-amz-id-2` |
| `server_date`, `server_time` | Valid HTTP `Date` text and its UTC `std.time.Timestamp`, with whole-second precision |

Header names are ASCII case-insensitive. The first occurrence of the selected
name wins. Missing or malformed fields yield `.None`, with no search through
later values or bodies. Surrounding spaces and tabs are trimmed. IDs must be
nonempty and contain only ASCII letters, digits, `-`, `_`, `+`, `/` or `=`.
The limit is 256 bytes before trimming. Both date fields require a representable GMT date in IMF-fixdate
form with a matching weekday, such as `Sun, 06 Nov 1994 08:49:37 GMT`.
There is no local clock substitution or freshness check. DynamoDB's
[clock probe](services/dynamodb.md#server-time) retains its stricter rules.

### Custom diagnostics and concurrency

`aws.Capture` combines `aws.Observe` with `aws.Collect`. Each collection
scope owns a buffer. `aws.Captured.drain()` takes all events since the last
drain under a mutex. Shared scopes collect events in recording order, which
can differ from request order. For per-call attribution, create a fresh
scope and bind the client inside it in each task, as in `fetch_object`.
An already constructed client keeps its original transport.

For long-running clients, supply a non-failing `aws.Diagnostics` layer with
`aws.Observe` to process events directly without buffering them.

```blood
priv layer ReportStatus: aws.Diagnostics needs { std.sys.Stdio } {
    fn record(event: aws.Diagnostic) {
        if event.response is .Some(meta) {
            std.sys.Stdio.eprintln("${event.service_name} HTTP ${meta.status}")
        }
    }
}

priv fn list() -> lambda.ListFunctionsOutput
    needs { aws.Transport, std.sys.Stdio } fails { aws.Error } {
    provide { ReportStatus, aws.Observe, lambda.Live() } {
        lambda.Client.list_functions(lambda.ListFunctionsInput {})?
    }
}
```

Hooks run synchronously and may be called concurrently. Keep them short.
The event includes only a fixed service label (`.Other` for unknown names)
and the metadata above. Paths, query strings, credentials, tokens, payloads,
error messages and other headers stay out of the event. Treat IDs as
untrusted correlation values. The SDK logs nothing by default.

## Pagination

Call `input.next_page(page)?` on ListObjectsV2, ListObjectVersions,
ListMultipartUploads, ListParts, Query, Scan, ListTables, ListTagsOfResource, DescribeInstances or ListFunctions.
v0.3.0 also supports DescribeSecurityGroups, ListLayers, ListLayerVersions, ListFunctionUrlConfigs,
ListAliases, ListCodeSigningConfigs, ListFunctionsByCodeSigningConfig,
ListFunctionEventInvokeConfigs, ListFunctionVersionsByCapacityProvider,
ListProvisionedConcurrencyConfigs, GetDurableExecutionHistory,
GetDurableExecutionState, ListDurableExecutionJobs, ListDurableExecutionsByFunction,
ListCapacityProviders, ListEventSourceMappings and ListVersionsByFunction.
The five EC2 inventory reads also support `next_page`.
The helper preserves filters, limits and all cursor components without doing
I/O. It returns `.None` at the end and rejects an immediately repeated cursor.
An empty result can still have another page. Set an overall page budget if
you need protection against longer cycles.

## Errors and retries

Every operation still fails with `aws.Error`. Use the operation's classifier
to branch on a known service code while retaining the status and message.

```blood
priv fn is_missing(err: aws.Error) -> bool {
    s3.GetObjectError.classify(err) == .Some(.NoSuchKey)
}
```

Unknown service codes return `.Some(.Other(code))`. Transport and other
non-service failures return `.None`. The generated classifiers use the
pinned Smithy models. The EC2 model omits operation errors, so the
[generator](../codegen/extras.blood) supplies a reviewed set of codes.
For example, `InvalidInstanceID.NotFound` maps to `.InvalidInstanceIDNotFound`.
[Lambda Invoke](../aws/lambda/generated/invoke.blood) now recognizes all 45
modeled errors. Update exhaustive matches on `InvokeError` when upgrading
from v0.2.0, which recognized nine.

Use `input.replay_policy()` to inspect a valid request's eligibility for
automatic retransmission. See [retry behavior](configuration.md#timeouts-and-retries)
for details. An eligible request still obeys the configured attempt limit
and deadline.
