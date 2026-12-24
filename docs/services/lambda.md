[All services](../../README.md#services) · [Installation](../installation.md)

# Lambda

Provide `lambda.Live()` over `aws.Transport`. The v0.2.0 release supports
`list_functions` and `invoke`. The checkout also provides three read operations.

## List functions

Each call fetches one page. Use `input.next_page(page)?` to preserve the
marker and page size. The client rejects an immediately repeated marker.

```blood
priv fn count_functions() -> u64 needs { lambda.Client } fails { aws.Error } {
    let input = lambda.ListFunctionsInput {}
    let count: u64 = 0
    loop {
        let page = lambda.Client.list_functions(input)?
        count += page.functions.len()
        let .Some(next) = input.next_page(page)? else { return count }
        input = next
    }
}
```

## Read function settings and tags (checkout)

Pass a function name or ARN to `get_function_concurrency`. Its
`reserved_concurrent_executions` field distinguishes an absent setting
(`.None`) from an explicit limit of zero (`.Some(0)`). Use a resource ARN
for `list_tags`. The client checks both labels before sending the request.

```blood
priv fn read_tags(arn: str) -> Option<Map<str, str>> needs { lambda.Client } fails { aws.Error } {
    let result = lambda.Client.list_tags(lambda.ListTagsInput { resource: arn.clone() })?
    result.tags
}
```

## List layers (checkout)

```blood
priv fn layers() -> lambda.ListLayersOutput needs { lambda.Client } fails { aws.Error } {
    lambda.Client.list_layers(lambda.ListLayersInput {
        compatible_architecture: .Some(.Arm64), compatible_runtime: .Some(.Python312),
        states: .Some([.Active, .Pending]), max_items: .Some(25),
    })?
}
```

When supplied, `max_items` must be 1–50 and `states` must have 1–5 entries.
Call `input.next_page(page)?` to carry the filters into the next request.
The optional `page.layers` distinguishes an omitted list from an empty one.
Unknown state, runtime and architecture values are preserved as `.Unknown(str)`.
An omitted version number in a matching version record defaults to zero.

## Invoke a function

Set `function_name` on `lambda.InvokeInput`. Supply the payload as bytes and
optionally set `qualifier` or request a log tail with `log_type: .Some(.Tail)`.

| `invocation_type` | Behavior | Automatic retries |
| --- | --- | --- |
| `.RequestResponse` | Synchronous invocation, the default | No |
| `.Event` | Asynchronous invocation | No |
| `.DryRun` | Check invocation permissions without executing the function | Eligible |

A synchronous call may return HTTP 200 with a function failure. Inspect
`function_error` before using the response payload.

[Inputs, outputs and service](../../aws/lambda/generated) ·
[Shared example](../../examples/common/sample.blood) ·
[Retry policy](../configuration.md#timeouts-and-retries)
