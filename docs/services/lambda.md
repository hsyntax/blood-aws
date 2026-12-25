[All services](../../README.md#services) · [Installation](../installation.md)

# Lambda

Provide `lambda.Live()` over `aws.Transport`. The v0.2.0 release supports
`list_functions` and `invoke`. The checkout provides 26 additional reads and
[partition-aware Lambda endpoints](../configuration.md#lambda-routing-checkout).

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

## Aliases, scaling and event settings (checkout)

Alias names must contain a non-digit. An alias can route a fraction of
invocations to a second version. The SDK checks the weight is in `[0, 1]`.

```blood
priv fn weight(version: str) -> Option<f64> needs { lambda.Client } fails { aws.Error } {
    let alias = lambda.Client.get_alias(lambda.GetAliasInput {
        function_name: "demo", name: "live",
    })?
    let .Some(routing) = alias.routing_config else { return .None }
    let .Some(weights) = routing.additional_version_weights else { return .None }
    weights.lookup(version)
}
```

Use `get_function_event_invoke_config` for asynchronous retry settings.
Its optional `last_modified` is a `std.time.Timestamp` with nanosecond
precision. `get_function_recursion_config` and `get_runtime_management_config`
expose the function’s recursion and runtime update policies.

`get_function_scaling_config` requires a numeric version or
`r"$LATEST.PUBLISHED"`. It returns separate requested and applied settings.
`get_provisioned_concurrency_config` requires a qualifier and preserves a
reported count of zero.

## Policies and code signing (checkout)

Use `get_policy` for a function and `get_resource_policy` for a resource
ARN. Pass the raw ARN, including slashes in a runtime name. The signer
escapes each slash inside the ARN once. Both calls return the policy
document as an optional string along with its optional revision ID.

`get_function_code_signing_config` returns the attached configuration ARN.
Pass that ARN to `get_code_signing_config` to read the allowed publishers
and the policy for untrusted artifacts.

## Configuration pages (checkout)

Call `input.next_page(page)?` to preserve the function, version, filters
and page size. The marker is opaque.

| Operation | Required input | Optional page size |
| --- | --- | --- |
| `list_aliases` | Function name | 1–10,000 |
| `list_code_signing_configs` | None | 1–10,000 |
| `list_functions_by_code_signing_config` | Code signing configuration ARN | 1–10,000 |
| `list_function_event_invoke_configs` | Function name | 1–50 |
| `list_function_versions_by_capacity_provider` | Capacity provider name or ARN | 1–50 |
| `list_provisioned_concurrency_configs` | Function name | 1–50 |

## Account usage and function URLs (checkout)

`get_account_settings(lambda.GetAccountSettingsInput {})` returns optional
`account_limit` and `account_usage` records. Counts with a modeled default
use zero. An omitted `unreserved_concurrent_executions` stays `.None`.

```blood
priv fn live_url() -> str needs { lambda.Client } fails { aws.Error } {
    let config = lambda.Client.get_function_url_config(lambda.GetFunctionUrlConfigInput {
        function_name: "demo", qualifier: .Some("live"),
    })?
    config.function_url
}
```

A function URL qualifier must be an alias containing at least one non-digit.
The decoder requires the URL, function ARN, creation and modification times
and authentication type. Unknown authentication values remain `.Unknown(str)`.
An absent CORS credential flag is distinct from `.Some(false)`.
Use `list_function_url_configs` with a function name and an optional page
size of 1–50. Its `function_url_configs` list is required, even on empty pages.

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

## Layer versions (checkout)

```blood
priv fn layer() -> lambda.GetLayerVersionOutput needs { lambda.Client } fails { aws.Error } {
    lambda.Client.get_layer_version(lambda.GetLayerVersionInput {
        layer_name: "tools", version_number: 9,
    })?
}
```

`get_layer_version` and `get_layer_version_policy` accept a layer name or
ARN and require a positive version number within the signed 64-bit range.
With a version ARN, use `get_layer_version_by_arn` and pass the raw ARN.
The SDK supplies the fixed query parameter. Treat the returned content
location as sensitive.

`list_layer_versions` accepts architecture and runtime filters and a page
size of 1–50. Both new listings preserve filters and labels with
`input.next_page(page)?` and reject an immediately repeated marker.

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
