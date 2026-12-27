# Capturing AWS response metadata

Bind `aws.Capture` after the `aws.Call` implementation and before the generated
client. Use `try` so a service error leaves the diagnostics available to inspect.
This example uses the `aws` and `aws.sts` packages and runs offline.

```blood
test "record a failed STS request" {
    let denied = aws.HttpResponse {
        status: 403,
        headers: [aws.Header { name: "x-amzn-requestid", value: "sts-1" }],
        body: std.bytes.of_str("<ErrorResponse><Error><Code>ExpiredToken</Code></Error></ErrorResponse>"),
    }
    provide { aws.mock.Backend([.Ok(move denied)]), aws.Capture, aws.sts.Sts.Live } {
        let result = try aws.sts.Sts.get_caller_identity(aws.sts.GetCallerIdentityRequest {})
        assert result is .Err(aws.Error { kind: .Service, code: "ExpiredToken", .. })
        assert aws.Captured.drain() == [aws.Diagnostic {
            service_name: .STS,
            response: .Some(aws.ResponseMetadata { status: 403 }),
        }]
        assert aws.mock.Recorder.requests()[0].operation == "GetCallerIdentity"
        assert aws.mock.Recorder.remaining() == 0
    }
}
```

## What gets recorded

Each completed `Call.send` produces one event. Its label comes from a fixed
set of SDK service IDs. Unknown services use `.Other`. A successful response
or a service error with an HTTP status gives `.Some(metadata)`. A client-side
failure gives `.None`. Validation failures before `send` produce no event.
Payload decoding happens after capture, so a 200 can accompany a decoding
error. The typed result determines whether the operation succeeded.

Retries internal to `aws.Call.Live` produce one final outcome. With an explicit
`aws.Call.Retry(policy)` layer, place `aws.Capture` after that layer to see
the final outcome, or before it to see each send it makes. Token generation,
presigning, stream reads and uploads through `begin` pass through without events.

`aws.Capture` combines `aws.Collect` and `aws.Observe`. A drain atomically
takes every event since the last drain, in recording order. For concurrent
calls, give each task its own capture scope and bind its client inside it.
For long-lived clients, use a custom `aws.Diagnostics` layer followed by
`aws.Observe` to process each `record(event: aws.Diagnostic)` without buffering.

## Selected headers

`HttpResponse.metadata()` and `Error.metadata()` use the same rules. The latter
returns an option. Some services, including STS, discard error headers to
protect sensitive values. Their service errors expose only the status here,
even when the HTTP response included a request ID.

| Field | Source |
| --- | --- |
| `status` | HTTP status |
| `request_id` | First present spelling in priority order `x-amzn-requestid`, `x-amz-request-id`, `x-amzn-request-id` |
| `extended_request_id` | S3 `x-amz-id-2` |
| `server_date`, `server_time` | Valid HTTP `Date` text and the corresponding UTC `std.time.Timestamp` |

The first occurrence wins, ignoring ASCII case, even if malformed. Surrounding
spaces and tabs are trimmed. IDs are limited to 256 bytes before trimming and
must contain one or more ASCII letters, digits or characters from `-_+/=`.
Dates must fit the timestamp range, use GMT and give the correct weekday, as
in `Sun, 06 Nov 1994 08:49:37 GMT`. Missing or malformed values stay absent.
The hook never uses local time, body IDs, error messages or request fields
beyond the service label.

## Scripting calls

`aws.mock.Backend` accepts a vector of `Result<aws.HttpResponse, aws.Error>`.
Use `aws.mock.text(status, body)` for text replies, `.Ok(response)` for custom
headers or binary payloads and `.Err(error)` for direct failures. Non-2xx
responses go through the runtime's service error decoder. The mock supplies
deterministic UUIDs for idempotency tokens and handles buffered sends only.
It bypasses endpoint resolution, signing and network I/O.

Each send consumes one reply, including failures. After exhaustion, sends
fail with `MockExhausted` and still appear in `aws.mock.Recorder.requests()`.
This snapshot includes full request bodies and headers, which may contain
secrets. Keep it in tests. `aws.mock.Recorder.remaining()` counts unused replies.
