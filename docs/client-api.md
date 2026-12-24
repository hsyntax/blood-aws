[blood-aws](../README.md) · [Installation](installation.md) · [Configuration](configuration.md)

# Using the unified clients

Version v0.2.0 combines the split clients and changes several fields from
v0.1.0. [Install all SDK packages](installation.md) at the same version.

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

## Pagination

Call `input.next_page(page)?` on ListObjectsV2, ListObjectVersions,
ListMultipartUploads, ListParts, Query, Scan, DescribeInstances or ListFunctions.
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
