# Buffered HTTPS transport

Provide `aws.curl.Raw` and `aws.curl.Live` around the clients that share a
connection pool. The pool retains up to eight idle curl handles. Concurrent
requests lease separate handles, and returning a handle clears its request
settings while keeping its connections. Leaving the layer closes the idle
handles. The pool does not limit the number of concurrent requests.

The defaults allow ten seconds for connecting, thirty seconds for each
request including connection setup, 64 KiB of response headers and 16 MiB
of body. The deadline applies to each transport attempt. Use
`aws.curl.Configured` instead of `aws.curl.Live` to change these settings
except for the header limit.

```blood
provide {
    aws.curl.Raw,
    aws.curl.Configured(aws.curl.Options {
        connect_timeout_ms: 2_000,
        request_timeout_ms: 15_000,
        max_response_bytes: 4_194_304,
    }),
} {
    // Provide the signer, call layer and clients here.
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
the signed STS, Lambda and S3 requests, connection reuse, redirect handling,
response limits and timeouts. A second loopback exchange checks four
[S3 requests and responses](../../docs/verification/interop.md#s3-headers)
against Go SDK recordings, including duplicate response fields.
The pool model checks ownership, overflow,
open failures and eventual shutdown. Metadata tests never contact a real
metadata endpoint.
