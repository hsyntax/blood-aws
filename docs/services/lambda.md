[All services](../../README.md#services) · [Installation](../installation.md)

# Lambda

Provide `lambda.Live()` over `aws.Transport`. The SDK supports
`list_functions` and `invoke`.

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

[Inputs, outputs and service](../../aws/lambda/client.blood) ·
[Shared example](../../examples/common/sample.blood) ·
[Retry policy](../configuration.md#timeouts-and-retries)
