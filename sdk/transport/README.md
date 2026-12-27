# Buffered HTTPS transport

Use `aws.curl.SigV4` with `aws.curl.Signed(options)` for ordinary AWS
requests. These layers delegate signing to libcurl at dispatch. The
request carries the service and region. The transport resolves the
credentials for each attempt, attaches any session token and gives the
key material to libcurl. Unsigned exchanges skip credential lookup.
With a fixed session, install both layers at the application entry point.

```blood
provide { std.sys.Host, aws.curl.Raw, aws.CredentialsProvider.Static(creds) } {
    provide {
        aws.curl.SigV4, aws.curl.Signed(aws.curl.Options {}),
        aws.Call.Live(config), aws.sts.Sts.Live,
    } {
        aws.sts.Sts.get_caller_identity(aws.sts.GetCallerIdentityRequest {})?
    }
}
```

For default or renewable credentials, see the [provider](../providers/README.md)
and [role](../roles/README.md) examples. The outer `aws.curl.Live` transport
serves unsigned bootstrap calls. Both `Live` and `Configured` reject requests
marked for signing at dispatch. They also handle requests already signed
with the explicit Blood signer. That development signer uses unaudited
`std.crypto` and supports presigning and S3 Express session authentication.
The libcurl signer does not implement those features or switch to it automatically.

Install a libcurl build with AWS SigV4 support. Versions before 8.10
[sort complete header lines](https://github.com/curl/curl/blob/curl-8_9_0/lib/http_aws_sigv4.c#L251)
instead of [sorting header names](https://github.com/curl/curl/blob/curl-8_10_0/lib/http_aws_sigv4.c#L281).
When one name prefixes another in a way that would change the order,
the transport returns `CurlHeaderOrder` before sending. Examples include
conditional S3 copies and SSE-KMS requests with a key ID. Upgrade libcurl
to keep these fields and sign them together. Before libcurl 8.14, the
transport passes the [escaped path](https://github.com/curl/curl/pull/17129)
to the non-S3 signer separately from the original wire target.

## Pooling and limits

A pool retains up to eight idle handles. Concurrent requests lease separate
handles, and returning a handle resets its options while keeping connections.
Leaving the layer closes idle handles. The pool does not limit concurrency.

Defaults allow ten seconds for connecting, thirty seconds per attempt and
64 KiB of response headers. The remaining call deadline also bounds the
attempt, including credential lookup. Responses default to 16 MiB unless
the request specifies a limit. S3 GetObject requests default to 64 MiB.
`Options.max_response_bytes` caps either limit.

```blood
let options = aws.curl.Options {
    connect_timeout_ms: 2_000,
    request_timeout_ms: 15_000,
    max_response_bytes: 4_194_304,
}
```

Timeouts and the response limit must be positive and fit in a signed
32-bit integer. A timeout returns `aws.error.TIMEOUT`. A response exceeding
the configured bounds returns `aws.error.RESPONSE_TOO_LARGE`. Set
`ca_bundle` to a PEM file for a private trust root. An empty path selects
the platform default. Hostname verification stays on. The transport sends
HTTP/1.1 over TLS, buffers responses, ignores proxy settings and returns
redirects to the caller.

## Instance and task credentials

Provide `aws.curl.MetadataLive` alongside `aws.curl.Raw` when the credential
chain needs task or instance roles. This layer has a separate pool, builds
only the permitted ECS and IMDSv2 requests to fixed link-local addresses,
and never accepts an endpoint override. It allows one second for connecting,
three seconds per request, 4 KiB for a token or role name, and 64 KiB for a
credentials document.

## Verification

From the repository root, run `blood test sdk/transport` with Python 3,
OpenSSL and libcurl development headers installed. The loopback test uses
a fresh certificate and synthetic keys. Its independent HTTPS peer checks
STS, Lambda and S3 signatures from both signers, connection reuse, redirects,
response limits and timeouts. A second loopback exchange checks four
[S3 requests and responses](../../docs/verification/interop.md#s3-headers)
against Go SDK recordings, including duplicate response fields.
The pool model checks ownership, overflow,
open failures and eventual shutdown. Metadata tests never contact a real
metadata endpoint.
